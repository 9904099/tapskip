// Package native applies validated system input to the local host after the
// remote user has separately been granted control by the local user.
package native

import (
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Event struct {
	Action         string
	Phase          string
	X, Y           float64
	Button         int
	DeltaX, DeltaY float64
	Key            string
	Down           *bool
	Text           string
}

// Apply decodes the JSON-compatible map already validated by the relay.
// Platform files provide the only real implementation.
var Hook func(Event) error
var ReleaseHook func()

// Release clears any keys or mouse buttons still held by the last authorized
// session. Platform backends own the actual pressed state.
func Release() error {
	if ReleaseHook != nil {
		ReleaseHook()
	}
	return release()
}

func Apply(m map[string]any) error {
	e := Event{Action: stringValue(m["action"]), Phase: stringValue(m["phase"]), Button: intValue(m["button"]),
		DeltaX: floatValue(m["deltaX"]), DeltaY: floatValue(m["deltaY"]), Key: stringValue(m["key"]), Text: stringValue(m["text"])}
	e.X, e.Y = floatValue(m["x"]), floatValue(m["y"])
	if v, ok := m["down"].(bool); ok {
		e.Down = &v
	}
	if e.Action == "release" {
		return Release()
	}
	if err := validate(e); err != nil {
		return err
	}
	if err := guard(e); err != nil {
		return err
	}
	if Hook != nil {
		return Hook(e)
	}
	return apply(e)
}

func validate(e Event) error {
	switch e.Action {
	case "pointer":
		if math.IsNaN(e.X) || math.IsNaN(e.Y) || math.IsInf(e.X, 0) || math.IsInf(e.Y, 0) ||
			e.X < 0 || e.X > 1 || e.Y < 0 || e.Y > 1 || e.Button < 0 || e.Button > 2 {
			return errors.New("指针输入超出范围")
		}
		if e.Phase != "down" && e.Phase != "move" && e.Phase != "up" && e.Phase != "cancel" {
			return errors.New("未知指针动作")
		}
	case "wheel":
		if math.IsNaN(e.DeltaX) || math.IsNaN(e.DeltaY) || math.IsInf(e.DeltaX, 0) || math.IsInf(e.DeltaY, 0) ||
			e.DeltaX < -2000 || e.DeltaX > 2000 || e.DeltaY < -2000 || e.DeltaY > 2000 {
			return errors.New("滚轮范围无效")
		}
	case "key":
		if e.Down == nil || (e.Phase != "down" && e.Phase != "up") || e.Key == "" ||
			utf8.RuneCountInString(e.Key) > 32 || strings.IndexFunc(e.Key, unicode.IsControl) >= 0 {
			return errors.New("键盘事件无效")
		}
	case "text":
		if e.Text == "" || utf8.RuneCountInString(e.Text) > 256 ||
			strings.IndexFunc(e.Text, func(r rune) bool { return r == 0 || r == '\r' || r == '\n' }) >= 0 {
			return errors.New("输入文本无效")
		}
	default:
		return errors.New("未知系统输入动作")
	}
	return nil
}

func stringValue(v any) string { s, _ := v.(string); return s }
func intValue(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}
func floatValue(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}
