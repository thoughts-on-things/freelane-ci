{{template "boot.ps1" .}}
Invoke-Command -Session $session { (Get-CimInstance Win32_OperatingSystem).Caption }
Remove-PSSession $session
