{{/* Creates and boots a VM over the base image, then opens a PowerShell Direct session as $session. */ -}}
$ErrorActionPreference = 'Stop'
$name = {{q .VM}}
New-VHD -Path {{q .Disk}} -ParentPath {{q .Config.Base}} -Differencing | Out-Null
New-VM -Name $name -Generation 2 -VHDPath {{q .Disk}} -SwitchName {{q .Config.Switch}} -MemoryStartupBytes ({{.Config.MemoryMB}} * 1MB) | Out-Null
Set-VM -Name $name -ProcessorCount {{.Config.CPUs}} -StaticMemory -AutomaticCheckpointsEnabled $false -AutomaticStopAction TurnOff
Start-VM -Name $name
$user = {{q .Config.User}}
$credential = New-Object System.Management.Automation.PSCredential($user, (ConvertTo-SecureString {{q .Config.Password}} -AsPlainText -Force))
$deadline = (Get-Date).AddSeconds({{.BootSeconds}})
while ($true) {
  try { $session = New-PSSession -VMName $name -Credential $credential -ErrorAction Stop; break }
  catch {
    if ((Get-Date) -gt $deadline) { throw "the VM didn't accept the account $user within {{.BootSeconds}}s: $_" }
    Start-Sleep -Seconds 2
  }
}
