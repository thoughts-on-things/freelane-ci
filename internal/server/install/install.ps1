# Installs freelane-agent and makes this computer a workstation of the Freelane
# control plane at {{.URL}}, which runs your own CI jobs on it.
#
#   irm {{.URL}}/agent/install.ps1 | iex
$ErrorActionPreference = 'Stop'

$server = '{{.URL}}'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$file = "freelane-agent-windows-$arch.exe"
$sums = @{
{{- range .Files}}{{if .Windows}}
  '{{.Name}}' = '{{.Sum}}'
{{- end}}{{end}}
}
if (-not $sums.ContainsKey($file)) { throw "freelane: this control plane has no agent for windows/$arch" }

# Program Files, which only administrators can change: the agent runs as a service.
$dir = Join-Path $env:ProgramFiles 'Freelane'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$tmp = Join-Path $dir "$file.download"
Invoke-WebRequest -Uri "$server/agent/$file" -OutFile $tmp -UseBasicParsing
if ((Get-FileHash -Path $tmp -Algorithm SHA256).Hash.ToLower() -ne $sums[$file]) {
  Remove-Item $tmp
  throw "freelane: the download doesn't match its checksum; try again"
}
$exe = Join-Path $dir 'freelane-agent.exe'
# An upgrade replaces the running agent; up starts it again.
Stop-Service -Name 'dev.freelane.agent' -ErrorAction SilentlyContinue
Move-Item -Force -Path $tmp -Destination $exe
Write-Host "Installed $exe"
& $exe up $server
