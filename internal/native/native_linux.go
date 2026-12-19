//go:build linux

package native

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

var linuxInput struct {
	sync.Mutex
	buttons map[int]bool
	keys    map[string]bool
}

// The Linux adapter is for local X11 test fixtures. It injects only into the
// DISPLAY inherited by this process and never discovers another machine.
func apply(e Event) error {
	linuxInput.Lock()
	defer linuxInput.Unlock()
	if linuxInput.buttons == nil {
		linuxInput.buttons = make(map[int]bool)
		linuxInput.keys = make(map[string]bool)
	}
	switch e.Action {
	case "pointer":
		x, y, err := displayPoint(e.X, e.Y)
		if err != nil {
			return err
		}
		if _, err := runX("mousemove", strconv.Itoa(x), strconv.Itoa(y)); err != nil {
			return err
		}
		button := e.Button + 1
		if button < 1 || button > 3 {
			return errors.New("不支持的鼠标按键")
		}
		switch e.Phase {
		case "down":
			linuxInput.buttons[button] = true
			_, err = runX("mousedown", strconv.Itoa(button))
		case "up", "cancel":
			delete(linuxInput.buttons, button)
			_, err = runX("mouseup", strconv.Itoa(button))
		case "move":
			err = nil
		default:
			err = errors.New("未知指针动作")
		}
		return err
	case "wheel":
		click := func(delta float64, positive, negative string) error {
			n := int(delta / 40)
			if n > 10 {
				n = 10
			}
			if n < -10 {
				n = -10
			}
			button := negative
			if n > 0 {
				button = positive
			}
			for i := 0; i < abs(n); i++ {
				if _, err := runX("click", button); err != nil {
					return err
				}
			}
			return nil
		}
		// X11 buttons 4/5 are vertical and 6/7 horizontal. The workbench
		// negates browser deltas: negative means down/right.
		if err := click(e.DeltaY, "4", "5"); err != nil {
			return err
		}
		return click(e.DeltaX, "6", "7")
	case "key":
		key := xKey(e.Key)
		if key == "" {
			return errors.New("不支持的键盘动作")
		}
		if e.Down != nil && *e.Down {
			linuxInput.keys[key] = true
			_, err := runX("keydown", key)
			return err
		}
		delete(linuxInput.keys, key)
		_, err := runX("keyup", key)
		return err
	case "text":
		_, err := runX("type", "--clearmodifiers", "--delay", "2", e.Text)
		return err
	default:
		return errors.New("未知系统输入动作")
	}
}

func release() error {
	linuxInput.Lock()
	defer linuxInput.Unlock()
	var first error
	for key := range linuxInput.keys {
		if _, err := runX("keyup", key); err != nil && first == nil {
			first = err
		}
		delete(linuxInput.keys, key)
	}
	for button := range linuxInput.buttons {
		if _, err := runX("mouseup", strconv.Itoa(button)); err != nil && first == nil {
			first = err
		}
		delete(linuxInput.buttons, button)
	}
	return first
}

func displayPoint(nx, ny float64) (int, int, error) {
	out, err := runX("getdisplaygeometry")
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, errors.New("无法读取显示尺寸")
	}
	w, errW := strconv.Atoi(fields[0])
	h, errH := strconv.Atoi(fields[1])
	if errW != nil || errH != nil || w < 1 || h < 1 {
		return 0, 0, errors.New("无法读取显示尺寸")
	}
	x, y := MapPointer(nx, ny, Rect{Width: w, Height: h})
	return x, y, nil
}

func runX(args ...string) (string, error) {
	if os.Getenv("DISPLAY") == "" {
		return "", errors.New("没有可操作的图形显示")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "xdotool", args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("本机输入未送达: %s", msg)
	}
	return string(out), nil
}

func xKey(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	switch key {
	case "tab", "enter", "space", "backspace", "delete", "home", "end", "pageup", "pagedown":
		return key
	case "key_home":
		return "home"
	case "insert":
		return "Insert"
	case "capslock":
		return "Caps_Lock"
	case "printscreen", "prtsc":
		return "Print"
	case "contextmenu", "apps":
		return "Menu"
	case "escape", "esc":
		return "Escape"
	case "arrowleft", "left":
		return "Left"
	case "arrowright", "right":
		return "Right"
	case "arrowup", "up":
		return "Up"
	case "arrowdown", "down":
		return "Down"
	case "control", "ctrl":
		return "ctrl"
	case "shift", "alt", "meta", "win", "super", "os":
		if key == "win" || key == "super" || key == "os" {
			return "super"
		}
		return key
	case "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		return strings.ToUpper(key)
	}
	if len([]rune(key)) == 1 {
		return key
	}
	return ""
}

// Monitors reports the X11 screen as one monitor (test backend only).
func Monitors() ([]Monitor, error) {
	out, err := runX("getdisplaygeometry")
	if err != nil {
		return nil, err
	}
	var w, h int
	if _, err := fmt.Sscanf(strings.TrimSpace(out), "%d %d", &w, &h); err != nil || w < 1 || h < 1 {
		return nil, errors.New("无法读取显示尺寸")
	}
	return []Monitor{{Name: "X11", Rect: Rect{Width: w, Height: h}, Primary: true}}, nil
}
