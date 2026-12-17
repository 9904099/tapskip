package relay

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"tapskip.local/client/internal/native"
)

type message struct {
	Type, Name, Kind string
	CanShare         *bool
	CanInput         *bool
	JPEGOnly         bool
	Peer, ID, Source string
	X, Y             *float64
	Text             string
	Step             int
	Action           string
	Phase            string
	Button           int
	DeltaX, DeltaY   float64
	Key              string
	Down             *bool
}

type session struct {
	id, phase, source string
	host, viewer      *client
	grant             uint64
	system            string // none | requested | allowed
	sysGen            uint64
	inputToken        string
	timer             *time.Timer
}

// The same lock protects both endpoints. A surviving timer callback can only
// end the exact session and stage of consent for which it was scheduled.
func (s *server) expire(q *session, pending bool, after time.Duration) {
	q.timer = time.AfterFunc(after, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if q.host.sharing == q && (q.phase == "pending") == pending {
			s.end(q, "共享已超时")
		}
	})
}

func (q *session) notify(reason string) {
	for role, c := range map[string]*client{"host": q.host, "viewer": q.viewer} {
		peer := q.host
		if c == q.host {
			peer = q.viewer
		}
		event := map[string]any{"type": "session", "id": q.id, "role": role, "phase": q.phase, "peer": peer.device, "system": q.system}
		if reason != "" {
			event["reason"] = reason
		}
		if q.source != "" {
			event["source"] = q.source
		}
		if role == "host" && q.system == "allowed" && q.inputToken != "" {
			event["inputToken"] = q.inputToken
		}
		c.send(event)
	}
}

func (s *server) end(q *session, reason string) {
	q.timer.Stop()
	if q.system != "" && q.host.local {
		_ = native.Release()
	}
	q.phase = "ended"
	q.system = ""
	q.sysGen++
	q.inputToken = ""
	q.host.sharing, q.viewer.sharing = nil, nil
	q.host.Busy, q.viewer.Busy = false, false
	q.notify(reason)
	s.broadcast(q.host.login.username)
}

func (s *server) handle(c *client, m message) string {
	name := c.login.username
	if c.Name == "" {
		if m.Type != "hello" {
			return "请先发送设备信息"
		}
		m.Name = strings.TrimSpace(m.Name)
		if m.Name == "" || utf8.RuneCountInString(m.Name) > 48 || strings.IndexFunc(m.Name, unicode.IsControl) >= 0 {
			return "设备名应为 1–48 个可显示字符"
		}
		if m.CanShare == nil || (m.Kind != "desktop" && m.Kind != "phone" && m.Kind != "tablet") {
			return "设备信息不完整"
		}
		c.Name, c.Kind, c.CanShare, c.JPEGOnly = m.Name, m.Kind, *m.CanShare, m.JPEGOnly
		if m.CanInput != nil {
			c.CanInput = c.CanInput || *m.CanInput
		}
		s.broadcast(name)
		return ""
	}
	q := c.sharing
	switch m.Type {
	case "ping":
		c.send(map[string]string{"type": "pong"})
		return ""
	case "availability":
		if q != nil || m.CanShare == nil {
			return "请在设备空闲时设置共享状态"
		}
		if c.CanShare != *m.CanShare {
			c.CanShare = *m.CanShare
			s.broadcast(name)
		}
		return ""
	case "capabilities":
		if m.CanInput == nil {
			return "能力状态格式错误"
		}
		if c.CanInput != *m.CanInput {
			c.CanInput = *m.CanInput
			s.broadcast(name)
			if q != nil && c == q.host && !c.CanInput && q.system != "" {
				q.system = ""
				q.sysGen++
				q.inputToken = ""
				if c.local {
					_ = native.Release()
				}
				q.notify("")
			}
		}
		return ""
	case "request":
		host := s.devices[name][m.Peer]
		if host == nil || host == c || !host.CanShare || host.sharing != nil || q != nil {
			return "设备不可用或正在共享"
		}
		q = &session{id: randomID(8), phase: "pending", host: host, viewer: c}
		q.inputToken = randomID(24)
		host.sharing, c.sharing = q, q
		host.Busy, c.Busy = true, true
		s.expire(q, true, time.Minute)
		q.notify("")
		s.broadcast(name)
		return ""
	}
	if q == nil || m.ID != q.id {
		return "共享已失效"
	}
	switch {
	case m.Type == "stop":
		s.end(q, "共享已结束")
		return ""
	case c == q.host && m.Type == "sys-release":
		q.system = ""
		q.sysGen++
		q.inputToken = ""
		if c.local {
			_ = native.Release()
		}
	case c == q.host && m.Type == "decline" && q.phase == "pending":
		s.end(q, "共享申请已被拒绝")
		return ""
	case c == q.host && m.Type == "accept" && q.phase == "pending":
		if m.Source != "board" && m.Source != "screen" {
			return "请选择共享来源"
		}
		q.source, q.phase = m.Source, "view"
		q.timer.Stop()
		s.expire(q, false, 2*time.Hour)
	case c == q.viewer && m.Type == "ask" && q.phase == "view":
		q.phase = "requested"
	case c == q.host && m.Type == "grant" && q.phase == "requested":
		q.phase = "control"
		q.grant++
	case c == q.host && m.Type == "revoke" && (q.phase == "requested" || q.phase == "control"):
		q.phase = "view"
	case c == q.viewer && m.Type == "sys-request" && q.phase != "pending" && q.source == "screen" && q.system == "":
		if !q.host.CanInput {
			return "对方未启用本机系统输入"
		}
		q.system = "requested"
	case c == q.host && m.Type == "sys-grant" && q.system == "requested" && q.source == "screen":
		if !q.host.CanInput {
			return "本机未接入系统输入执行器"
		}
		q.inputToken = randomID(24)
		q.system = "allowed"
		q.sysGen++
	case c == q.host && m.Type == "sys-revoke" && q.system != "":
		q.system = ""
		q.sysGen++
		q.inputToken = ""
		if c.local {
			_ = native.Release()
		}
	case c == q.viewer && m.Type == "sys" && q.system == "allowed" && q.source == "screen":
		return s.forwardSystem(q, m)
	case c == q.viewer && q.phase == "control":
		return q.annotate(m)
	default:
		return "当前状态不允许该操作"
	}
	q.notify("")
	return ""
}

// forwardSystem never executes a command itself. It validates a narrow input
// vocabulary and only relays it to the currently authorized host endpoint.
func (s *server) forwardSystem(q *session, m message) string {
	event := map[string]any{"type": "sys", "id": q.id, "action": m.Action}
	switch m.Action {
	case "pointer":
		if m.X == nil || m.Y == nil || *m.X < 0 || *m.X > 1 || *m.Y < 0 || *m.Y > 1 {
			return "指针坐标超出范围"
		}
		if m.Phase != "down" && m.Phase != "move" && m.Phase != "up" && m.Phase != "cancel" {
			return "未知指针动作"
		}
		if m.Button < 0 || m.Button > 2 {
			return "未知鼠标按键"
		}
		event["phase"], event["x"], event["y"], event["button"] = m.Phase, *m.X, *m.Y, m.Button
	case "wheel":
		if m.DeltaX < -2000 || m.DeltaX > 2000 || m.DeltaY < -2000 || m.DeltaY > 2000 {
			return "滚轮范围无效"
		}
		event["deltaX"], event["deltaY"] = m.DeltaX, m.DeltaY
	case "key":
		if m.Down == nil || (m.Phase != "down" && m.Phase != "up") || m.Key == "" ||
			utf8.RuneCountInString(m.Key) > 32 || strings.IndexFunc(m.Key, unicode.IsControl) >= 0 {
			return "键盘事件无效"
		}
		event["phase"], event["key"] = m.Phase, m.Key
		if m.Down != nil {
			event["down"] = *m.Down
		}
	case "text":
		if m.Text == "" || utf8.RuneCountInString(m.Text) > 256 || strings.IndexFunc(m.Text, func(r rune) bool { return r == 0 || r == '\r' || r == '\n' }) >= 0 {
			return "输入文本无效"
		}
		event["text"] = m.Text
	default:
		return "未知系统输入动作"
	}
	data, _ := json.Marshal(event)
	// Host page consumes the validated event and posts it to /api/native-input.
	q.host.enqueue(outgoing{kind: websocket.TextMessage, data: data, sharing: q, grant: q.sysGen, system: true})
	return ""
}

func (q *session) annotate(m message) string {
	event := map[string]any{"type": m.Type, "id": q.id}
	switch m.Type {
	case "mark":
		if m.X == nil || m.Y == nil || *m.X < 0 || *m.X > 1 || *m.Y < 0 || *m.Y > 1 {
			return "标注坐标超出范围"
		}
		event["x"], event["y"] = *m.X, *m.Y
	case "note":
		if m.Text == "" || utf8.RuneCountInString(m.Text) > 120 {
			return "标注文字限 1–120 个字符"
		}
		event["text"] = m.Text
	case "page":
		if q.source != "board" || (m.Step != -1 && m.Step != 1) {
			return "仅支持白板图片演示的上一页或下一页"
		}
		event["step"] = m.Step
	case "clear":
	default:
		return "未知标注类型"
	}
	data, _ := json.Marshal(event)
	q.host.enqueue(outgoing{kind: websocket.TextMessage, data: data, sharing: q, grant: q.grant})
	return ""
}

// Frames are relayed without transcoding. Check the negotiated container
// markers here. Each browser's media decoder handles full codec validation.
func (c *client) frame(data []byte) string {
	q := c.sharing
	if q == nil || c != q.host || q.source == "" || len(data) <= frameHeader || len(data) > frameHeader+maxMedia || string(data[:16]) != q.id {
		return "画面不属于当前已确认的共享"
	}
	media := data[frameHeader:]
	switch data[16] {
	case 1:
		if !bytes.HasPrefix(media, []byte{0xff, 0xd8, 0xff}) || !bytes.HasSuffix(media, []byte{0xff, 0xd9}) {
			return "JPEG 画面格式错误"
		}
	case 2, 3:
		if q.viewer.JPEGOnly || len(media) < 5 || !(bytes.HasPrefix(media, []byte{0, 0, 1}) || bytes.HasPrefix(media, []byte{0, 0, 0, 1})) {
			return "不支持此 H.264 画面"
		}
	default:
		return "不支持此画面格式"
	}
	if q.viewer.queuedMedia < 3 {
		q.viewer.queuedMedia++
		q.viewer.enqueue(outgoing{kind: websocket.BinaryMessage, data: data, sharing: q})
	}
	return ""
}
