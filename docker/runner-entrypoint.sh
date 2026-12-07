#!/usr/bin/env bash
# Fetch a single-use JIT config from the jit-broker, drop the broker token, run exactly one job.
set -euo pipefail

: "${FREELANE_BROKER_URL:?set FREELANE_BROKER_URL, for example http://jit-broker:8080}"
: "${FREELANE_BROKER_TOKEN:?set FREELANE_BROKER_TOKEN}"

config=""
for attempt in 1 2 3 4 5; do
  if response="$(curl -fsS --max-time 20 -X POST \
      -H "Authorization: Bearer ${FREELANE_BROKER_TOKEN}" \
      "${FREELANE_BROKER_URL%/}/jitconfig")"; then
    config="$(jq -r '.encoded_jit_config // empty' <<<"$response")"
    [[ -n "$config" ]] && break
  fi
  echo "freelane-runner: broker not ready (attempt ${attempt}); retrying" >&2
  sleep $((attempt * 5))
done
[[ -n "$config" ]] || { echo "freelane-runner: no JIT config from broker" >&2; exit 1; }

# Jobs inherit this process's environment; they must not see the broker token.
unset FREELANE_BROKER_TOKEN response
cd /home/runner
exec ./run.sh --jitconfig "$config"
