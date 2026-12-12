# Freelane runs this before every job on a workstation, so the machine runs only its owner's
# jobs: a job someone else started or re-ran fails here, before its first step.
$owner = '{{.}}'
# -ieq compares without case, and a missing variable never matches.
if ($env:GITHUB_ACTOR -ieq $owner -and $env:GITHUB_TRIGGERING_ACTOR -ieq $owner) { exit 0 }
$by = if ($env:GITHUB_TRIGGERING_ACTOR) { $env:GITHUB_TRIGGERING_ACTOR } else { 'someone else' }
Write-Output "::error::This runner is $owner's workstation, which runs only their own jobs. This one was started by $by; route it elsewhere."
exit 1
