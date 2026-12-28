//go:build !windows

package native

import (
	"os"
	"path/filepath"
)

func deliverDroppedFile(req FileDropRequest) (FileDropResult, error) {
	home, _ := os.UserHomeDir()
	destDir := os.TempDir()
	mode := "downloads"
	if home != "" {
		if req.Targeted {
			desk := filepath.Join(home, "Desktop")
			if st, err := os.Stat(desk); err == nil && st.IsDir() {
				destDir = desk
				mode = "desktop_position"
			}
		}
		if mode == "downloads" {
			dl := filepath.Join(home, "Downloads")
			if err := os.MkdirAll(dl, 0o755); err == nil {
				destDir = dl
			}
		}
	}
	destPath, finalName, err := MoveStagedFile(req.StagedPath, destDir, req.Name)
	if err != nil {
		return FileDropResult{}, err
	}
	return FileDropResult{
		Name:   finalName,
		Path:   destPath,
		Target: destPath,
		Mode:   mode,
	}, nil
}
