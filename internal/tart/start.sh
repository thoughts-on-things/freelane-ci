#!/bin/bash
# Runs in a fresh macOS VM with the job's single-use runner config on stdin: unpacks the runner
# the agent shared in, starts its one job in the background, and shuts the VM down after it.
set -euo pipefail
IFS= read -r jit
shared="/Volumes/My Shared Files"
runner="$HOME/actions-runner"
mkdir -p "$runner" "$HOME/freelane"
tar -xzf "$shared/kit/{{.Package}}" -C "$runner"
install -m 755 "$shared/job/{{.Hook}}" "$HOME/freelane/{{.Hook}}"
cd "$runner"
export {{.HookVariable}}="$HOME/freelane/{{.Hook}}"
# Detached, so the job outlives this exec session and the agent.
nohup /bin/bash -c './run.sh --jitconfig "$1"; sudo shutdown -h now' freelane-job "$jit" >"$HOME/freelane/job.log" 2>&1 </dev/null &
disown
