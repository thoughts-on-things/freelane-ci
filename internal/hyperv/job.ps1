# Runs once in a fresh Windows VM as a scheduled task: starts the runner's one job with the
# owner hook, then shuts the VM down so the agent deletes it.
$ErrorActionPreference = 'Stop'
$jit = Get-Content -Raw C:\freelane\jit
Remove-Item C:\freelane\jit
$env:{{.HookVariable}} = 'C:\freelane\{{.Hook}}'
# The runner runs the hook with PowerShell, which a fresh Windows may not allow scripts in.
$env:PSExecutionPolicyPreference = 'Bypass'
try {
  & C:\actions-runner\run.cmd --jitconfig $jit.Trim() *> C:\freelane\job.log
} finally {
  Stop-Computer -Force
}
