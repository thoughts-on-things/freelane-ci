#!/bin/sh
# Freelane runs this before every job on a workstation, so the machine runs only its owner's
# jobs: a job someone else started or re-ran fails here, before its first step.
owner='{{.}}'
lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }
if [ "$(lower "${GITHUB_ACTOR:-}")" = "$(lower "$owner")" ] && [ "$(lower "${GITHUB_TRIGGERING_ACTOR:-}")" = "$(lower "$owner")" ]; then
  exit 0
fi
echo "::error::This runner is $owner's workstation, which runs only their own jobs. This one was started by ${GITHUB_TRIGGERING_ACTOR:-someone else}; route it elsewhere."
exit 1
