package lockdown

import (
	"fmt"
	"strings"
)

const (
	// HelperLabel is the LaunchDaemon identifier installed in /Library/LaunchDaemons.
	HelperLabel = "com.wwhsaber.surge-vif-lockdown.helper"
	// HelperPlistPath is the LaunchDaemon plist location on macOS.
	HelperPlistPath = "/Library/LaunchDaemons/com.wwhsaber.surge-vif-lockdown.helper.plist"
)

// RenderHelperPlist returns a macOS LaunchDaemon plist invoking execPath in `watch` mode.
// On boot it writes /1 Reject Routes; while locked, whenever Surge restarts and creates a
// new utun interface, it automatically rebinds the 4 /2 routes to restore connectivity.
func RenderHelperPlist(execPath string, blockIPv6 bool) string {
	var args strings.Builder
	fmt.Fprintf(&args, "    <string>%s</string>\n", xmlEscape(execPath))
	args.WriteString("    <string>watch</string>\n")
	if blockIPv6 {
		args.WriteString("    <string>--ipv6</string>\n")
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>/var/log/surge-vif-lockdown.log</string>
  <key>StandardErrorPath</key>
  <string>/var/log/surge-vif-lockdown.log</string>
</dict>
</plist>
`, HelperLabel, args.String())
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}
