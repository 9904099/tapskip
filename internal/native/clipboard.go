package native

import (
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// MaxClipboardBytes bounds clipboard payloads synced over the control channel.
const MaxClipboardBytes = 1 << 20 // 1 MiB UTF-8 text

// ClipboardGetHook and ClipboardSetHook allow headless unit tests to intercept
// host clipboard reads and writes without touching the OS desktop clipboard.
var (
	ClipboardGetHook func() (string, error)
	ClipboardSetHook func(text string) error
	ClipboardSeqHook func() uint32
	mockClipSeq      atomic.Uint32
)

// NormalizeClipboardText validates UTF-8, normalizes CRLF/CR to LF for wire
// transport, and truncates safely on rune boundaries if oversized.
func NormalizeClipboardText(text string) string {
	if text == "" {
		return ""
	}
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "")
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if len(text) > MaxClipboardBytes {
		text = text[:MaxClipboardBytes]
		for len(text) > 0 && !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return text
}

// GetClipboardText returns the current plain-text system clipboard contents.
func GetClipboardText() (string, error) {
	if ClipboardGetHook != nil {
		txt, err := ClipboardGetHook()
		return NormalizeClipboardText(txt), err
	}
	txt, err := getClipboardText()
	if err != nil {
		return "", err
	}
	return NormalizeClipboardText(txt), nil
}

// SetClipboardText writes plain-text UTF-8 content into the system clipboard.
func SetClipboardText(text string) error {
	clean := NormalizeClipboardText(text)
	if ClipboardSetHook != nil {
		err := ClipboardSetHook(clean)
		if err == nil {
			mockClipSeq.Add(1)
		}
		return err
	}
	return setClipboardText(clean)
}

// ClipboardSeq returns a monotonic sequence token that changes whenever the OS
// clipboard changes, allowing low-overhead change detection.
func ClipboardSeq() uint32 {
	if ClipboardSeqHook != nil {
		return ClipboardSeqHook()
	}
	if ClipboardGetHook != nil || ClipboardSetHook != nil {
		return mockClipSeq.Load()
	}
	return clipboardSeq()
}

// GetClipboardFiles returns local file paths currently copied onto the OS
// clipboard (CF_HDROP on Windows), or nil if the clipboard does not hold files.
func GetClipboardFiles() ([]string, error) {
	if ClipboardGetHook != nil {
		return nil, nil
	}
	return getClipboardFiles()
}

// AllowElevatedFileDrop relaxes UIPI message filters for drag-and-drop messages
// when the process runs elevated on Windows (no-op elsewhere).
func AllowElevatedFileDrop() {
	allowElevatedFileDrop()
}
