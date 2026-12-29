# Freelane runs this before every job on a workstation, so the machine runs only its owner's
# own pushes and pull requests: anything else fails here, before its first step. The control
# plane already refuses such jobs; this is the second lock.
$owner = '{{.}}'
if ($env:GITHUB_EVENT_NAME -cne 'push' -and $env:GITHUB_EVENT_NAME -cne 'pull_request') {
    $event = if ($env:GITHUB_EVENT_NAME) { $env:GITHUB_EVENT_NAME } else { 'unknown' }
    Write-Output "::error::This runner is $owner's workstation, which runs only their own pushes and pull requests, not $event runs; route it elsewhere."
    exit 1
}
# -ieq compares without case, and a missing variable never matches.
if ($env:GITHUB_ACTOR -ieq $owner -and $env:GITHUB_TRIGGERING_ACTOR -ieq $owner) { exit 0 }
$by = if ($env:GITHUB_TRIGGERING_ACTOR) { $env:GITHUB_TRIGGERING_ACTOR } else { 'someone else' }
Write-Output "::error::This runner is $owner's workstation, which runs only their own pushes and pull requests. This one was started by $by; route it elsewhere."
exit 1
