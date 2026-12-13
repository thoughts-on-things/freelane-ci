package main

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// serviceName names the background service on every OS.
const (
	serviceName  = "dev.freelane.agent"
	serviceTitle = "Freelane workstation agent"
)

// serviceArgs is how a service starts the agent.
func serviceArgs(dir, log string) []string {
	args := []string{"run", "--dir", dir}
	if log != "" {
		args = append(args, "--log", log)
	}
	return args
}

// launchdPlist is the LaunchAgent that runs the agent in the owner's
// session, where Tart can start VMs, from login on.
func launchdPlist(exe string, args []string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + serviceName + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	for _, arg := range append([]string{exe}, args...) {
		fmt.Fprintf(&b, "    <string>%s</string>\n", xmlText(arg))
	}
	b.WriteString(`  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
</dict>
</plist>
`)
	return b.String()
}

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// systemdUnit is the user unit that runs the agent from login on, or from
// boot with lingering on.
func systemdUnit(exe string, args []string) string {
	words := make([]string, 0, len(args)+1)
	for _, arg := range append([]string{exe}, args...) {
		words = append(words, systemdQuote(arg))
	}
	return `[Unit]
Description=` + serviceTitle + `
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=` + strings.Join(words, " ") + `
Restart=always
RestartSec=10

[Install]
WantedBy=default.target
`
}

// systemdQuote quotes a word of an ExecStart line.
func systemdQuote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s)
	return `"` + s + `"`
}
