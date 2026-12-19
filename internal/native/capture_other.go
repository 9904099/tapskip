//go:build !windows

package native

import "errors"

// CaptureWindowBGRA is only implemented on Windows.
func CaptureWindowBGRA(uint64, int) ([]byte, int, int, int, int, error) {
	return nil, 0, 0, 0, 0, errors.New("此系统不支持单窗口帧捕获")
}

// ReleaseWindowCapture is a no-op outside Windows.
func ReleaseWindowCapture() {}
