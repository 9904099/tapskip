// Package lab models a single, in-memory practice session. Roles are labels in
// the local simulator, not identities that may be trusted across a network.
package lab

import (
	"encoding/json"
	"sync"
	"time"
	"unicode/utf8"
)

type Device struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	OS         string `json:"os"`
	Online     bool   `json:"online"`
	CanControl bool   `json:"canControl"`
}

var fixtures = []Device{
	{"phone", "我的手机", "phone", "Android 14", true, true},
	{"tablet", "Android 平板", "tablet", "HarmonyOS", true, false},
	{"studio", "书房电脑", "desktop", "Windows 11", true, true},
	{"legacy", "旧 Android 手机", "phone", "Android 6", false, false},
}

type Command struct {
	Revision  int    `json:"revision"`
	Action    string `json:"action"`
	Actor     string `json:"actor"`
	Peer      string `json:"peer"`
	Direction string `json:"direction"`
	Tile      int    `json:"tile"`
	Text      string `json:"text"`
}

// State contains only the synthetic board. A terminal transition discards it.
type State struct {
	Revision  int    `json:"revision"`
	ID        int    `json:"id"`
	Phase     string `json:"phase"`
	Peer      string `json:"peer"`
	Direction string `json:"direction"`
	ExpiresAt int64  `json:"expiresAt"`
	StartedAt int64  `json:"startedAt"`
	Reason    string `json:"reason"`
	Tile      int    `json:"tile"`
	Hits      int    `json:"hits"`
	Note      string `json:"note"`
}

type Result struct {
	State   State    `json:"state"`
	Devices []Device `json:"devices"`
	Error   string   `json:"error,omitempty"`
}

type Engine struct {
	mu       sync.Mutex
	state    State
	deadline time.Time
	now      func() time.Time
}

func New() *Engine { return &Engine{state: State{Phase: "idle"}, now: time.Now} }

func device(id string) Device {
	for _, d := range fixtures {
		if d.ID == id {
			return d
		}
	}
	return Device{}
}

func (e *Engine) enter(phase string, now time.Time, ttl time.Duration) {
	e.state.Phase = phase
	e.state.Revision++
	e.state.ExpiresAt = 0
	e.deadline = time.Time{}
	if ttl > 0 {
		e.deadline = now.Add(ttl)
		e.state.ExpiresAt = e.deadline.UnixMilli()
	}
}

func (e *Engine) finish(reason string) {
	s := e.state
	e.state = State{ID: s.ID, Revision: s.Revision + 1, Peer: s.Peer, Direction: s.Direction, Phase: "ended", Reason: reason}
	e.deadline = time.Time{}
}

func (e *Engine) expire(now time.Time) {
	if e.deadline.IsZero() || now.Before(e.deadline) {
		return
	}
	switch e.state.Phase {
	case "pending":
		e.finish("expired")
	case "loading":
		e.finish("frame-timeout")
	case "requested":
		e.enter("view", now, 0)
	}
}

func (e *Engine) apply(c Command, now time.Time) string {
	s := &e.state
	if c.Action == "read" {
		return ""
	}
	if c.Revision != s.Revision {
		return "状态已更新，请按当前画面重试"
	}
	host, controller := c.Actor == "host", c.Actor == "controller"
	active := s.Phase != "idle" && s.Phase != "ended"
	switch {
	case c.Action == "start" && controller && !active:
		if !device(c.Peer).Online {
			return "设备离线或不存在"
		}
		if c.Direction != "out" && c.Direction != "in" {
			return "请选择协助方向"
		}
		*s = State{ID: s.ID + 1, Revision: s.Revision, Peer: c.Peer, Direction: c.Direction}
		e.enter("pending", now, 60*time.Second)
	case c.Action == "allow-view" && host && s.Phase == "pending":
		e.enter("loading", now, 16*time.Second)
	case c.Action == "decline" && host && s.Phase == "pending":
		e.finish("declined")
	case c.Action == "frame" && c.Actor == "board" && s.Phase == "loading":
		s.StartedAt = now.UnixMilli()
		e.enter("view", now, 0)
	case c.Action == "request" && controller && s.Phase == "view":
		if s.Direction == "out" && !device(s.Peer).CanControl {
			return "此演练设备只支持查看"
		}
		e.enter("requested", now, 30*time.Second)
	case c.Action == "grant" && host && s.Phase == "requested":
		e.enter("control", now, 0)
	case c.Action == "revoke" && host && (s.Phase == "requested" || s.Phase == "control"):
		e.enter("view", now, 0)
	case c.Action == "tile" && controller && s.Phase == "control":
		if c.Tile < 1 || c.Tile > 9 {
			return "请选择练习板中的格子"
		}
		s.Tile, s.Hits = c.Tile, s.Hits+1
		s.Revision++
	case c.Action == "note" && controller && s.Phase == "control":
		if utf8.RuneCountInString(c.Text) > 40 {
			return "练习文字最多 40 个字符"
		}
		s.Note = c.Text
		s.Revision++
	case c.Action == "stop" && active && (host || controller):
		if s.Phase == "pending" {
			e.finish("cancelled")
		} else {
			e.finish("stopped")
		}
	case c.Action == "disconnect" && active && c.Actor == "board":
		e.finish("disconnected")
	case c.Action == "home" && s.Phase == "ended" && c.Actor == "board":
		*s = State{ID: s.ID, Revision: s.Revision + 1, Phase: "idle"}
	default:
		return "当前角色或会话状态不支持这项操作"
	}
	return ""
}

// Dispatch is the shared JSON boundary for Wails and the offline WASM preview.
func (e *Engine) Dispatch(input string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	e.expire(now)
	var c Command
	errText := "请求格式错误"
	if len(input) <= 4096 && json.Unmarshal([]byte(input), &c) == nil {
		errText = e.apply(c, now)
	}
	encoded, _ := json.Marshal(Result{State: e.state, Devices: fixtures, Error: errText})
	return string(encoded)
}
