//go:build !windows && !linux

package native

import "errors"

func apply(Event) error {
	return errors.New("此系统未接入原生输入注入，请在 Windows 或 Android 被控端使用")
}

func release() error { return nil }

// Monitors is not available on this platform.
func Monitors() ([]Monitor, error) { return nil, nil }
