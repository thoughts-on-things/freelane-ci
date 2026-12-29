#!/bin/sh
# Freelane runs this before every job on a workstation, so the machine runs only its owner's
# own pushes and pull requests: anything else fails here, before its first step. The control
# plane already refuses such jobs; this is the second lock.
owner='{{.}}'
lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }
case "${GITHUB_EVENT_NAME:-}" in
  push | pull_request) ;;
  *)
    echo "::error::This runner is $owner's workstation, which runs only their own pushes and pull requests, not ${GITHUB_EVENT_NAME:-unknown} runs; route it elsewhere."
    exit 1
    ;;
esac
if [ "$(lower "${GITHUB_ACTOR:-}")" = "$(lower "$owner")" ] && [ "$(lower "${GITHUB_TRIGGERING_ACTOR:-}")" = "$(lower "$owner")" ]; then
  exit 0
fi
echo "::error::This runner is $owner's workstation, which runs only their own pushes and pull requests. This one was started by ${GITHUB_TRIGGERING_ACTOR:-someone else}; route it elsewhere."
exit 1
