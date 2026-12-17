// Package legacy translates a PadRelay 1.x Android agent's device WebSocket
// protocol to TapSkip's attended host protocol. Nothing in this package grants
// input: TapSkip sessions and their separate host grants remain authoritative.
package legacy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxControl = 64 << 10

var legacyID = regexp.MustCompile(`^[\p{L}\p{N}_.:@ -]{1,128}$`)
var legacyName = regexp.MustCompile(`^[^\p{Cc}\p{Cf}]{1,96}$`)

type Register struct {
	Owner         string
	ID, Name      string
	Width, Height int
	Rooted        bool
	Caps          []string
}

// AccountCredentials are accepted only by the gateway's own login exchange;
// the returned Register drops the password.
func ParseRegister(data []byte) (Register, string, string, error) {
	if len(data) == 0 || len(data) > MaxControl || !utf8.Valid(data) {
		return Register{}, "", "", errors.New("旧设备注册帧无效")
	}
	var m struct {
		Type     string   `json:"t"`
		Username string   `json:"username"`
		Password string   `json:"password"`
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		Width    int      `json:"width"`
		Height   int      `json:"height"`
		Rooted   bool     `json:"rooted"`
		Caps     []string `json:"caps"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF || m.Type != "register" ||
		m.Username == "" || m.Password == "" || !legacyID.MatchString(m.ID) ||
		!legacyName.MatchString(m.Name) || m.Width < 0 || m.Width > 32768 || m.Height < 0 || m.Height > 32768 || len(m.Caps) > 16 {
		return Register{}, "", "", errors.New("旧设备注册信息不完整")
	}
	for _, capName := range m.Caps {
		if capName == "" || len(capName) > 32 || strings.IndexFunc(capName, unicode.IsControl) >= 0 {
			return Register{}, "", "", errors.New("旧设备能力声明无效")
		}
	}
	return Register{ID: m.ID, Name: m.Name, Width: m.Width, Height: m.Height, Rooted: m.Rooted, Caps: append([]string(nil), m.Caps...)}, m.Username, m.Password, nil
}

// Input maps a TapSkip system event to PadRelay messages. Each message is
// returned in order; none is sent before TapSkip's separate host grant.
func Input(event map[string]any) ([]map[string]any, error) {
	action, _ := event["action"].(string)
	switch action {
	case "pointer":
		phase, _ := event["phase"].(string)
		x, okX := number(event["x"])
		y, okY := number(event["y"])
		if !okX || !okY || x < 0 || x > 1 || y < 0 || y > 1 {
			return nil, errors.New("旧设备指针坐标无效")
		}
		if phase != "down" && phase != "move" && phase != "up" && phase != "cancel" {
			return nil, errors.New("旧设备指针阶段无效")
		}
		if phase == "cancel" {
			phase = "up"
		}
		return []map[string]any{{"t": "touch", "a": phase, "x": x, "y": y}}, nil
	case "key":
		key, _ := event["key"].(string)
		down, ok := event["down"].(bool)
		if !ok || key == "" || utf8.RuneCountInString(key) > 32 || strings.IndexFunc(key, unicode.IsControl) >= 0 {
			return nil, errors.New("旧设备键盘事件无效")
		}
		if !down {
			return nil, nil
		}
		switch strings.ToLower(key) {
		case "back", "home", "recents":
			return []map[string]any{{"t": "key", "k": strings.ToLower(key)}}, nil
		default:
			if utf8.RuneCountInString(key) == 1 {
				return []map[string]any{{"t": "text", "text": key}}, nil
			}
			return nil, errors.New("旧设备不支持此按键")
		}
	case "text":
		text, _ := event["text"].(string)
		if text == "" || utf8.RuneCountInString(text) > 256 || strings.IndexFunc(text, func(r rune) bool { return r == 0 || r == '\r' || r == '\n' }) >= 0 {
			return nil, errors.New("旧设备文字输入无效")
		}
		return []map[string]any{{"t": "text", "text": text}}, nil
	case "wheel":
		dy, _ := number(event["deltaY"])
		if dy < -2000 || dy > 2000 {
			return nil, errors.New("旧设备滚动量无效")
		}
		if dy == 0 {
			return nil, nil
		}
		return []map[string]any{{"t": "scroll2", "x": 0.5, "y": 0.5, "dy": dy}}, nil
	default:
		return nil, errors.New("旧设备不支持此输入动作")
	}
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// Release stops old in-flight touch state, clears a still-held pointer, and
// asks the old agent to end its capture only after the TapSkip session ends.
func Release() []map[string]any {
	return []map[string]any{
		{"t": "touch", "a": "cancel", "x": 0, "y": 0},
		{"t": "touch", "a": "up", "x": 0, "y": 0},
	}
}
