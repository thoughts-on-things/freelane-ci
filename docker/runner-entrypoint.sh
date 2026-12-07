#!/usr/bin/env bash
# Get a single-use JIT config, scrub every credential from the environment, run exactly one job.
#
# Three ways to get the config:
# - Given: FREELANE_JIT_CONFIG, set by the freelaned autoscaler when it starts this container.
# - Direct: FREELANE_APP_ID + FREELANE_APP_KEY (+ FREELANE_ORG or FREELANE_REPO, FREELANE_LABELS).
#   The entrypoint signs an App JWT and asks GitHub itself. Use it where containers can't reach a
#   broker (for example one Docker network per app). The key is gone before the job starts.
# - Broker: FREELANE_BROKER_URL + FREELANE_BROKER_TOKEN, served by `freelane runner broker`.
set -euo pipefail

api="${GITHUB_API_URL:-https://api.github.com}"
api="${api%/}"

b64url() { base64 -w0 | tr '+/' '-_' | tr -d '='; }

github() {
  local method=$1 path=$2 token=$3 body=${4:-}
  curl -fsS --max-time 20 -X "$method" \
    -H "Accept: application/vnd.github+json" \
    -H "Authorization: Bearer ${token}" \
    -H "User-Agent: freelane-runner" \
    ${body:+-H "Content-Type: application/json" --data "$body"} \
    "${api}/${path}"
}

direct_config() {
  : "${FREELANE_LABELS:?set FREELANE_LABELS, for example self-hosted,linux,x64,freelane-pool}"
  local scope now header payload signature jwt installation token labels body
  if [[ -n "${FREELANE_ORG:-}" ]]; then scope="orgs/${FREELANE_ORG}"
  elif [[ -n "${FREELANE_REPO:-}" ]]; then scope="repos/${FREELANE_REPO}"
  else echo "freelane-runner: set FREELANE_ORG or FREELANE_REPO" >&2; return 1; fi

  now=$(date +%s)
  header=$(printf '{"alg":"RS256","typ":"JWT"}' | b64url)
  payload=$(printf '{"iat":%d,"exp":%d,"iss":"%s"}' $((now - 60)) $((now + 540)) "$FREELANE_APP_ID" | b64url)
  # Secret stores often flatten newlines; accept literal \n too.
  signature=$(printf '%s' "${header}.${payload}" \
    | openssl dgst -sha256 -binary -sign <(printf '%b' "${FREELANE_APP_KEY}") | b64url)
  jwt="${header}.${payload}.${signature}"

  installation=$(github GET "${scope}/installation" "$jwt" | jq -r .id)
  token=$(github POST "app/installations/${installation}/access_tokens" "$jwt" | jq -r .token)
  # GitHub adds self-hosted, os and arch labels itself; the API takes only custom ones.
  labels=$(jq -cn --arg labels "$FREELANE_LABELS" \
    '$labels | split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(length > 0 and (ascii_downcase | IN("self-hosted","linux","windows","macos","x64","arm64") | not)))')
  body=$(jq -cn --arg name "${FREELANE_RUNNER_PREFIX:-freelane}-$(head -c4 /dev/urandom | od -An -tx1 | tr -d ' \n')" \
    --argjson group "${FREELANE_RUNNER_GROUP_ID:-1}" --argjson labels "$labels" \
    '{name: $name, runner_group_id: $group, labels: $labels, work_folder: "_work"}')
  github POST "${scope}/actions/runners/generate-jitconfig" "$token" "$body" | jq -r '.encoded_jit_config // empty'
}

broker_config() {
  : "${FREELANE_BROKER_TOKEN:?set FREELANE_BROKER_TOKEN}"
  curl -fsS --max-time 20 -X POST -H "Authorization: Bearer ${FREELANE_BROKER_TOKEN}" \
    "${FREELANE_BROKER_URL%/}/jitconfig" | jq -r '.encoded_jit_config // empty'
}

config="${FREELANE_JIT_CONFIG:-}"
if [[ -z "$config" ]]; then
  if [[ -n "${FREELANE_APP_KEY:-}" ]]; then
    : "${FREELANE_APP_ID:?set FREELANE_APP_ID}"
    fetch=direct_config
  elif [[ -n "${FREELANE_BROKER_URL:-}" ]]; then
    fetch=broker_config
  else
    echo "freelane-runner: set FREELANE_JIT_CONFIG, FREELANE_APP_ID and FREELANE_APP_KEY, or FREELANE_BROKER_URL and FREELANE_BROKER_TOKEN" >&2
    exit 1
  fi

  for attempt in 1 2 3 4 5; do
    config="$($fetch || true)"
    [[ -n "$config" ]] && break
    echo "freelane-runner: no JIT config yet (attempt ${attempt}); retrying" >&2
    sleep $((attempt * 5))
  done
  [[ -n "$config" ]] || { echo "freelane-runner: giving up without a JIT config" >&2; exit 1; }
fi

# freelaned's cache: the runner sets ACTIONS_RESULTS_URL for every step, which would hide the
# cache's address. Rename the variable it writes (in UTF-16, as .NET stores strings) so the
# one from this environment reaches actions/cache. The same patch as
# https://github.com/falcondev-oss/github-actions-cache-server. Fail rather than run jobs that
# would silently miss the cache.
if [[ -n "${ACTIONS_RESULTS_URL:-}" ]]; then
  worker="${RUNNER_HOME:-/home/runner}/bin/Runner.Worker.dll"
  utf16() { sed 's/./&\\x00/g' <<<"$1"; }
  sed -i "s/$(utf16 ACTIONS_RESULTS_URL)/$(utf16 ACTIONS_RESULTS_ORL)/g" "$worker"
  if LC_ALL=C grep -qaP "$(utf16 ACTIONS_RESULTS_URL)" "$worker" || ! LC_ALL=C grep -qaP "$(utf16 ACTIONS_RESULTS_ORL)" "$worker"; then
    echo "freelane-runner: could not point this runner version at the cache in ${worker}" >&2
    exit 1
  fi
fi

# Jobs inherit this process's environment. exec replaces it, so nothing below survives into the job.
unset FREELANE_APP_KEY FREELANE_APP_ID FREELANE_BROKER_TOKEN FREELANE_JIT_CONFIG
cd "${RUNNER_HOME:-/home/runner}"
exec ./run.sh --jitconfig "$config"
