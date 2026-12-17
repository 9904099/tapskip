package padrelayclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginListAndConsoleURL(t *testing.T) {
	var auth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			var in map[string]string
			if json.NewDecoder(r.Body).Decode(&in) != nil || in["username"] != "alice" || in["password"] != "testing-only" {
				http.Error(w, "账号或密码错误", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "session": "sess.1", "username": "alice"})
		case "/api/devices":
			auth = r.Header.Get("Authorization")
			if auth != "Bearer sess.1" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"account": "alice", "devices": []map[string]any{{
				"id": "phone-01", "name": "测试手机", "caps": []string{"h264", "touch"},
				"width": 1080, "height": 2400, "online": true, "age": 3, "lan": "192.168.1.9",
			}}})
		case "/api/logout":
			auth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	c, err := New(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(context.Background(), "alice", "testing-only"); err != nil {
		t.Fatal(err)
	}
	devices, err := c.Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ID != "phone-01" || devices[0].Name != "测试手机" ||
		devices[0].Width != 1080 || devices[0].Height != 2400 || !devices[0].Online || devices[0].LAN != "192.168.1.9" {
		t.Fatalf("unexpected devices: %+v", devices)
	}
	if auth != "Bearer sess.1" {
		t.Fatalf("authorization header = %q", auth)
	}
	console, err := c.ConsoleURL("phone-01")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(console, server.URL+"/console?") || !strings.Contains(console, "device=phone-01") || !strings.Contains(console, "s=sess.1") {
		t.Fatalf("unexpected console url: %s", console)
	}
	if err := c.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.LoggedIn() {
		t.Fatal("logout retained session")
	}
}

func TestLoginErrorsAndAddressValidation(t *testing.T) {
	for _, raw := range []string{"", "https://a.example/path", "ftp://a.example", "https://user:pw@a.example", "https://a.example?x=1", "https://a.example#x"} {
		if _, err := New(raw); err == nil {
			t.Errorf("accepted relay address %q", raw)
		}
	}
	c, err := New("relay.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if c.Server() != "https://relay.example.test" {
		t.Fatalf("normalized server = %q", c.Server())
	}
	if err := c.Login(context.Background(), "", "pw"); err == nil {
		t.Fatal("accepted empty username")
	}
	if _, err := c.Devices(context.Background()); err == nil {
		t.Fatal("listed devices before login")
	}
	if _, err := c.ConsoleURL(""); err == nil {
		t.Fatal("accepted empty device for console")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "账号或密码错误", http.StatusUnauthorized)
	}))
	defer server.Close()
	bad, err := New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = bad.Login(context.Background(), "alice", "wrong")
	if err == nil || err.Error() != "账号或密码错误" {
		t.Fatalf("unexpected login error: %v", err)
	}
}
