package legacy

import (
	"encoding/json"
	"testing"
)

func TestParseRegisterAndInputMapping(t *testing.T) {
	reg, user, pass, err := ParseRegister([]byte(`{"t":"register","username":"old_user","password":"secret","id":"PHONE-01","name":"测试手机","width":1080,"height":2248,"rooted":false,"caps":["h264","touch","snapshot","h264-au"]}`))
	if err != nil || reg.ID != "PHONE-01" || reg.Name != "测试手机" || reg.Width != 1080 || reg.Height != 2248 || user != "old_user" || pass != "secret" || len(reg.Caps) != 4 {
		t.Fatalf("register: %+v %q %q %v", reg, user, pass, err)
	}
	for _, bad := range []string{
		``, `not json`, `{"t":"heartbeat"}`, `{"t":"register","id":"x","name":"x"}`,
		`{"t":"register","username":"u","password":"p","id":"x y\n","name":"x"}`,
		`{"t":"register","username":"u","password":"p","id":"x","name":"x","width":-1}`,
	} {
		if _, _, _, err := ParseRegister([]byte(bad)); err == nil {
			t.Errorf("invalid register accepted: %s", bad)
		}
	}
	tests := []struct {
		event map[string]any
		want  string
	}{
		{map[string]any{"action": "pointer", "phase": "down", "x": 0.25, "y": 0.75}, "touch"},
		{map[string]any{"action": "pointer", "phase": "cancel", "x": 0.25, "y": 0.75}, "touch"},
		{map[string]any{"action": "key", "key": "back", "down": true}, "key"},
		{map[string]any{"action": "key", "key": "a", "down": true}, "text"},
		{map[string]any{"action": "text", "text": "你好 TapSkip"}, "text"},
		{map[string]any{"action": "wheel", "deltaY": -120}, "scroll2"},
	}
	for _, tt := range tests {
		out, err := Input(tt.event)
		if err != nil || len(out) != 1 || out[0]["t"] != tt.want {
			t.Fatalf("input %+v -> %#v, %v; want %s", tt.event, out, err, tt.want)
		}
		if _, err := json.Marshal(out[0]); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := Input(map[string]any{"action": "key", "key": "a", "down": false}); err != nil || len(out) != 0 {
		t.Fatalf("keyup should be inert for legacy text mapping: %#v %v", out, err)
	}
	for _, bad := range []map[string]any{
		{"action": "pointer", "phase": "down", "x": 2, "y": 0},
		{"action": "pointer", "phase": "fly", "x": 0, "y": 0},
		{"action": "key", "key": "enter", "down": true},
		{"action": "text", "text": "line\nbreak"},
		{"action": "wheel", "deltaY": 3000},
		{"action": "exec", "cmd": "tap"},
	} {
		if _, err := Input(bad); err == nil {
			t.Errorf("invalid input accepted: %#v", bad)
		}
	}
	if rel := Release(); len(rel) != 2 || rel[0]["a"] != "cancel" || rel[1]["a"] != "up" {
		t.Fatalf("release mapping: %#v", rel)
	}
}
