{{template "boot.ps1" .}}
Invoke-Command -Session $session { New-Item -ItemType Directory -Force -Path C:\freelane | Out-Null }
Copy-Item -ToSession $session -Path {{q .Config.Kit}} -Destination C:\freelane\runner.zip
Copy-Item -ToSession $session -Path (Join-Path {{q .Work}} {{q .Hook}}) -Destination C:\freelane\{{.Hook}}
Copy-Item -ToSession $session -Path (Join-Path {{q .Work}} 'job.ps1') -Destination C:\freelane\job.ps1
# The job runs as a scheduled task, so it outlives this session and the agent.
Invoke-Command -Session $session -ArgumentList {{q .JIT}}, {{q .Config.User}}, {{q .Config.Password}} -ScriptBlock {
  param($jit, $user, $password)
  $ErrorActionPreference = 'Stop'
  Expand-Archive -Path C:\freelane\runner.zip -DestinationPath C:\actions-runner -Force
  Set-Content -Path C:\freelane\jit -Value $jit -NoNewline
  $action = New-ScheduledTaskAction -Execute powershell.exe -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\freelane\job.ps1'
  Register-ScheduledTask -TaskName freelane-job -Action $action -User $user -Password $password -RunLevel Highest | Out-Null
  Start-ScheduledTask -TaskName freelane-job
}
Remove-PSSession $session
