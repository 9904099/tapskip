package main

import (
	"os"
	"strings"
	"unicode"
)

// hostEvent is the Wails event carrying padrelay.HostSignal to the window.
const hostEvent = "padrelay:host"

// webviewArgs keep screen capture and encoding running while the client
// window is minimized or covered (Chromium otherwise throttles timers and
// renderers of background windows).
const webviewArgs = "--disable-background-timer-throttling --disable-renderer-backgrounding --disable-backgrounding-occluded-windows"

// keepCaptureAwake appends webviewArgs through WebView2's documented
// WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS variable, preserving existing flags.
func keepCaptureAwake() {
	const name = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"
	_ = os.Setenv(name, mergeArgs(os.Getenv(name), webviewArgs))
}

func mergeArgs(existing, extra string) string {
	have := map[string]bool{}
	out := strings.Fields(existing)
	for _, arg := range out {
		have[arg] = true
	}
	for _, arg := range strings.Fields(extra) {
		if !have[arg] {
			out = append(out, arg)
			have[arg] = true
		}
	}
	return strings.Join(out, " ")
}

// hostIdentity derives the PadRelay device id ("pc-<host>") and display name
// from the computer name. The id keeps letters, digits, '-', '_' and '.'.
func hostIdentity(hostname string) (string, string) {
	name := strings.TrimSpace(hostname)
	if name == "" {
		name = "windows-pc"
	}
	var id strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			id.WriteRune(r)
		} else {
			id.WriteByte('-')
		}
	}
	clean := "pc-" + id.String()
	if len(clean) > 64 {
		clean = clean[:64]
		for !utf8ValidPrefix(clean) {
			clean = clean[:len(clean)-1]
		}
	}
	return clean, name
}

func utf8ValidPrefix(s string) bool {
	return strings.ToValidUTF8(s, "\uFFFD") == s
}

func desktopHostIdentity() (string, string) {
	name, _ := os.Hostname()
	return hostIdentity(name)
}
