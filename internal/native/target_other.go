//go:build !windows

package native

import "errors"

// ListWindows is only implemented on Windows.
func ListWindows() ([]WindowInfo, error) { return nil, nil }

// NewWindowTarget is only implemented on Windows.
func NewWindowTarget(uint64) (WindowTarget, error) {
	return nil, errors.New("此系统不支持单窗口模式")
}

// PrepareWindow is only implemented on Windows.
func PrepareWindow(uint64) (WindowInfo, error) {
	return WindowInfo{}, errors.New("此系统不支持单窗口模式")
}
