#!/bin/sh
# Installs freelane-agent and makes this computer a workstation of the Freelane
# control plane at {{.URL}}, which runs your own CI jobs on it.
#
#   curl -fsSL {{.URL}}/agent/install.sh | sh
set -eu

server='{{.URL}}'
case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) echo "freelane: $(uname -s) isn't supported; use install.ps1 on Windows" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) echo "freelane: no agent for $(uname -m) processors" >&2; exit 1 ;;
esac
file="freelane-agent-$os-$arch"
case "$file" in
{{- range .Files}}{{if not .Windows}}
  {{.Name}}) sum={{.Sum}} ;;
{{- end}}{{end}}
  *) echo "freelane: this control plane has no agent for $os/$arch" >&2; exit 1 ;;
esac

dir="${FREELANE_INSTALL_DIR:-$HOME/.local/bin}"
mkdir -p "$dir"
tmp="$(mktemp "$dir/.freelane-agent.XXXXXX")"
trap 'rm -f "$tmp"' EXIT
curl -fsSL "$server/agent/$file" -o "$tmp"
if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$tmp" | cut -d ' ' -f 1)"
else
  got="$(shasum -a 256 "$tmp" | cut -d ' ' -f 1)"
fi
if [ "$got" != "$sum" ]; then
  echo "freelane: the download doesn't match its checksum; try again" >&2
  exit 1
fi
chmod 755 "$tmp"
mv "$tmp" "$dir/freelane-agent"
trap - EXIT
echo "Installed $dir/freelane-agent"
exec "$dir/freelane-agent" up "$server"
