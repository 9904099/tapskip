package relay

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"sync"

	"tapskip.local/client/internal/native"
)

// Input backend calls may be slow on a busy desktop. Keep the HTTP handler
// bounded and never hold the relay mutex while waiting for the OS.
var nativeRun sync.Mutex

type nativeInputRequest struct {
	ID    string          `json:"id"`
	Token string          `json:"token"`
	Event json.RawMessage `json:"event"`
}

type nativeCheckRequest struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

func nativeInputEnabled() bool { return os.Getenv("TAPSKIP_NATIVE_INPUT") == "1" }

func inputLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NativeInputAllowed checks the session, host connection, token rotation and
// explicit native-input activation before anything reaches the OS backend.
func (s *server) NativeInputAllowed(id, token string) bool {
	if id == "" || token == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, group := range s.devices {
		for _, c := range group {
			q := c.sharing
			if q != nil && q.host == c && q.id == id && q.system == "allowed" &&
				q.source == "screen" && c.CanInput &&
				subtle.ConstantTimeCompare([]byte(q.inputToken), []byte(token)) == 1 {
				return true
			}
		}
	}
	return false
}

// nativeSessionOwned reports whether the logged-in account has the session
// whose host endpoint is the caller. The caller identity comes from the
// hub-issued login cookie, never from the input request itself.
func (s *server) nativeSessionOwned(l *login, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.devices[l.username] {
		q := c.sharing
		if q != nil && q.host == c && q.id == id && q.host.login == l {
			return true
		}
	}
	return false
}

// nativeCheck authorizes an input event without executing it. A trusted local
// bridge on the controlled workstation uses it to confirm that the Hub still
// allows the session token, then executes the event on this machine itself.
// Remote Hub hosts never touch an OS input backend for bridged workbenches.
func (s *server) nativeCheck(w http.ResponseWriter, l *login, r *http.Request) {
	var req nativeCheckRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || !decode(body, &req) || req.ID == "" || req.Token == "" {
		respond(w, 400, "error", "系统输入授权请求格式错误")
		return
	}
	if !s.nativeSessionOwned(l, req.ID) || !s.NativeInputAllowed(req.ID, req.Token) {
		respond(w, 403, "error", "当前没有允许的系统控制")
		return
	}
	respond(w, 200, "ok", "true")
}

// nativeInput is the controlled machine's execution endpoint. Invalid input
// is rejected before any backend is called. Authorization is checked again
// while holding the backend serialization lock, immediately before
// native.Apply, so a revoke cannot slip in while a request waits for the OS
// backend.
func (s *server) nativeInput(w http.ResponseWriter, l *login, r *http.Request) {
	if !nativeInputEnabled() {
		respond(w, 501, "error", "此 Hub 未启用本机系统输入")
		return
	}
	// The event must come from the host page on the controlled machine. A
	// remote viewer or a browser on another computer must never cause input
	// to be injected into the Hub host itself.
	if !inputLoopback(r.RemoteAddr) {
		respond(w, 403, "error", "系统输入只能由被控本机页面发起")
		return
	}
	var req nativeInputRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || !decode(body, &req) || len(req.Event) > 4096 ||
		req.ID == "" || req.Token == "" {
		respond(w, 400, "error", "系统输入请求格式错误")
		return
	}
	if !s.NativeInputAllowed(req.ID, req.Token) {
		respond(w, 403, "error", "当前没有允许的系统控制")
		return
	}
	if !s.nativeSessionOwned(l, req.ID) {
		respond(w, 403, "error", "系统输入不属于当前会话")
		return
	}
	var event map[string]any
	if json.Unmarshal(req.Event, &event) != nil || event["type"] != "sys" || event["id"] != req.ID {
		respond(w, 400, "error", "系统输入事件错误")
		return
	}
	if !s.NativeInputAllowed(req.ID, req.Token) {
		respond(w, 403, "error", "系统控制许可已撤销")
		return
	}
	nativeRun.Lock()
	defer nativeRun.Unlock()
	if !s.NativeInputAllowed(req.ID, req.Token) {
		respond(w, 403, "error", "系统控制许可已撤销")
		return
	}
	if err := native.Apply(event); err != nil {
		respond(w, 501, "error", err.Error())
		return
	}
	respond(w, 200, "ok", "true")
}
