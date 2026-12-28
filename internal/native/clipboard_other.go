//go:build !windows

package native

import (
	"bytes"
	"os/exec"
	"strings"
	"sync"
)

var nonWinClip struct {
	sync.Mutex
	text string
	seq  uint32
}

func clipboardSeq() uint32 {
	if out, err := readX11Clipboard(); err == nil {
		nonWinClip.Lock()
		if out != nonWinClip.text {
			nonWinClip.text = out
			nonWinClip.seq++
		}
		seq := nonWinClip.seq
		nonWinClip.Unlock()
		return seq
	}
	nonWinClip.Lock()
	defer nonWinClip.Unlock()
	return nonWinClip.seq
}

func getClipboardText() (string, error) {
	if out, err := readX11Clipboard(); err == nil {
		nonWinClip.Lock()
		nonWinClip.text = out
		nonWinClip.Unlock()
		return out, nil
	}
	nonWinClip.Lock()
	defer nonWinClip.Unlock()
	return nonWinClip.text, nil
}

func setClipboardText(text string) error {
	nonWinClip.Lock()
	changed := nonWinClip.text != text
	nonWinClip.text = text
	if changed {
		nonWinClip.seq++
	}
	nonWinClip.Unlock()
	_ = writeX11Clipboard(text)
	return nil
}

func getClipboardFiles() ([]string, error) {
	return nil, nil
}

func allowElevatedFileDrop() {}

func readX11Clipboard() (string, error) {
	if p, err := exec.LookPath("xclip"); err == nil {
		out, err := exec.Command(p, "-selection", "clipboard", "-o").Output()
		if err == nil {
			return string(out), nil
		}
	}
	if p, err := exec.LookPath("xsel"); err == nil {
		out, err := exec.Command(p, "--clipboard", "--output").Output()
		if err == nil {
			return string(out), nil
		}
	}
	return "", exec.ErrNotFound
}

func writeX11Clipboard(text string) error {
	if p, err := exec.LookPath("xclip"); err == nil {
		cmd := exec.Command(p, "-selection", "clipboard", "-i")
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
	if p, err := exec.LookPath("xsel"); err == nil {
		cmd := exec.Command(p, "--clipboard", "--input")
		cmd.Stdin = bytes.NewBufferString(text)
		return cmd.Run()
	}
	return nil
}
