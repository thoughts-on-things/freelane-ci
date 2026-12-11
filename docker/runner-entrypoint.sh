#!/usr/bin/env bash
# Run exactly one job with the single-use JIT config the Freelane agent passed in, after
# scrubbing it from the environment the job inherits.
set -euo pipefail

config="${FREELANE_JIT_CONFIG:?freelane-runner: set FREELANE_JIT_CONFIG; the Freelane agent starts this image}"

# The agent's cache: the runner sets ACTIONS_RESULTS_URL for every step, which would hide the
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
unset FREELANE_JIT_CONFIG
cd "${RUNNER_HOME:-/home/runner}"
exec ./run.sh --jitconfig "$config"
