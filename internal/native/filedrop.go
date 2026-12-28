package native

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// FileDropRequest describes a transferred file staged on disk ready to be
// delivered to the remote target position (or default Downloads folder when
// Targeted is false).
type FileDropRequest struct {
	StagedPath string
	Name       string
	X          float64
	Y          float64
	Targeted   bool
}

// FileDropResult reports where and how the file was delivered on the host.
type FileDropResult struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Target string `json:"target"`
	Mode   string `json:"mode"`
}

// FileDropHook overrides platform delivery in unit tests.
var FileDropHook func(req FileDropRequest) (FileDropResult, error)

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// SanitizeFileName strips directory traversal, control characters, Windows
// illegal characters, trailing dots/spaces, and reserved DOS device names.
func SanitizeFileName(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndexAny(s, `/\`); idx >= 0 {
		s = s[idx+1:]
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || unicode.IsControl(r) {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.TrimRight(b.String(), ". ")
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		clean = "dropped-file"
	}
	stem := clean
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	if windowsReservedNames[strings.ToUpper(stem)] {
		clean = "_" + clean
	}
	if len(clean) > 200 {
		ext := filepath.Ext(clean)
		if len(ext) > 32 {
			ext = ext[:32]
		}
		base := clean[:200-len(ext)]
		clean = strings.TrimRight(base, ". ") + ext
	}
	return clean
}

// UniqueDestPath picks a non-colliding file path in dir, appending " (1)",
// " (2)", etc. before the extension when a file of the same name already exists.
func UniqueDestPath(dir, safeName string) string {
	candidate := filepath.Join(dir, safeName)
	if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate
	}
	ext := filepath.Ext(safeName)
	base := strings.TrimSuffix(safeName, ext)
	if base == "" {
		base = safeName
		ext = ""
	}
	for i := 1; i < 10000; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Lstat(next); errors.Is(err, os.ErrNotExist) {
			return next
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, os.Getpid(), ext))
}

// MoveStagedFile atomically moves (or cross-volume copies) stagedPath into
// destDir under a sanitized, collision-free name derived from origName.
func MoveStagedFile(stagedPath, destDir, origName string) (string, string, error) {
	if stagedPath == "" {
		return "", "", errors.New("临时文件路径为空")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", "", fmt.Errorf("创建目标目录失败: %w", err)
	}
	safe := SanitizeFileName(origName)
	destPath := UniqueDestPath(destDir, safe)
	finalName := filepath.Base(destPath)

	if err := os.Rename(stagedPath, destPath); err == nil {
		return destPath, finalName, nil
	}

	in, err := os.Open(stagedPath)
	if err != nil {
		return "", "", err
	}
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		_ = in.Close()
		return "", "", err
	}
	_, copyErr := io.Copy(out, in)
	_ = in.Close()
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(destPath)
		if copyErr != nil {
			return "", "", copyErr
		}
		return "", "", closeErr
	}
	_ = os.Remove(stagedPath)
	return destPath, finalName, nil
}

// DeliverDroppedFile delivers one staged file to the target position (or
// default Downloads folder when Targeted is false).
func DeliverDroppedFile(req FileDropRequest) (FileDropResult, error) {
	if req.StagedPath == "" {
		return FileDropResult{}, errors.New("未提供待投递文件")
	}
	if req.Targeted {
		if math.IsNaN(req.X) || math.IsNaN(req.Y) || math.IsInf(req.X, 0) || math.IsInf(req.Y, 0) {
			req.Targeted = false
		} else {
			if req.X < 0 {
				req.X = 0
			} else if req.X > 1 {
				req.X = 1
			}
			if req.Y < 0 {
				req.Y = 0
			} else if req.Y > 1 {
				req.Y = 1
			}
		}
	}
	if FileDropHook != nil {
		return FileDropHook(req)
	}
	return deliverDroppedFile(req)
}
