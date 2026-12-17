package relay

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func seedReader(t *testing.T, data string) {
	t.Helper()
	h, err := New(data, true)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(h)
	defer s.Close()
	body := []byte(`{"username":"reader","password":"testing-only"}`)
	req, _ := http.NewRequest("POST", s.URL+"/api/register", bytes.NewReader(body))
	req.Header.Set("Origin", s.URL)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.Client().Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("seed registration: %v %v", err, res)
	}
	res.Body.Close()
}

func TestDirectoryReadOnlySnapshot(t *testing.T) {
	data, feed := t.TempDir(), t.TempDir()
	seedReader(t, data)
	write := func(doc any) {
		b, _ := json.Marshal(doc)
		if err := os.WriteFile(filepath.Join(feed, "padrelay-v1.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UnixMilli()
	write(map[string]any{"version": 1, "reader": "reader", "updated": now, "devices": []any{
		map[string]any{"id": "PHONE-01", "name": "测试手机", "width": 1080, "height": 2248, "online": true, "caps": []string{"touch", "h264"}},
	}})
	h, err := (Directory{Path: feed, Reader: "reader"}).New(data, false)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(h)
	defer s.Close()
	login := func() *http.Cookie {
		req, _ := http.NewRequest("POST", s.URL+"/api/login", bytes.NewReader([]byte(`{"username":"reader","password":"testing-only"}`)))
		req.Header.Set("Origin", s.URL)
		req.Header.Set("Content-Type", "application/json")
		res, err := s.Client().Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("login: %v", err)
		}
		defer res.Body.Close()
		return res.Cookies()[0]
	}
	cookie := login()
	get := func() *http.Response {
		req, _ := http.NewRequest("GET", s.URL+"/api/legacy-directory", nil)
		req.AddCookie(cookie)
		req.Header.Set("Origin", s.URL)
		res, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := get()
	defer res.Body.Close()
	var snap inventory
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&snap) != nil || len(snap.Devices) != 1 || snap.Devices[0].ID != "PHONE-01" || snap.Reader != "" {
		t.Fatalf("unexpected snapshot %d %+v", res.StatusCode, snap)
	}
	write(map[string]any{"version": 1, "reader": "other", "updated": now, "devices": []any{}})
	res2 := get()
	res2.Body.Close()
	if res2.StatusCode != 503 {
		t.Fatalf("wrong reader accepted: %d", res2.StatusCode)
	}
	write(map[string]any{"version": 1, "reader": "reader", "updated": now - 16000, "devices": []any{}})
	res3 := get()
	res3.Body.Close()
	if res3.StatusCode != 503 {
		t.Fatalf("stale inventory accepted: %d", res3.StatusCode)
	}
	if _, err := (Directory{Path: feed, Reader: "reader"}).New(t.TempDir(), true); err == nil {
		t.Fatal("signup must be disabled")
	}
}
