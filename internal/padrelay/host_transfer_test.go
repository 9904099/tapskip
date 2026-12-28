package padrelay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"tapskip.local/client/internal/native"
)

func TestHostBidirectionalClipboardAndTargetedFileDrop(t *testing.T) {
	var clipMu sync.Mutex
	var clipVal string
	var clipSeq atomic.Uint32

	oldGet, oldSet, oldSeq, oldDrop := native.ClipboardGetHook, native.ClipboardSetHook, native.ClipboardSeqHook, native.FileDropHook
	t.Cleanup(func() {
		native.ClipboardGetHook = oldGet
		native.ClipboardSetHook = oldSet
		native.ClipboardSeqHook = oldSeq
		native.FileDropHook = oldDrop
	})
	native.ClipboardGetHook = func() (string, error) {
		clipMu.Lock()
		defer clipMu.Unlock()
		return clipVal, nil
	}
	native.ClipboardSetHook = func(text string) error {
		clipMu.Lock()
		clipVal = text
		clipSeq.Add(1)
		clipMu.Unlock()
		return nil
	}
	native.ClipboardSeqHook = func() uint32 { return clipSeq.Load() }

	dropDir := t.TempDir()
	dropped := make(chan struct {
		req  native.FileDropRequest
		body []byte
	}, 4)
	native.FileDropHook = func(req native.FileDropRequest) (native.FileDropResult, error) {
		b, err := os.ReadFile(req.StagedPath)
		if err != nil {
			return native.FileDropResult{}, err
		}
		dest, finalName, err := native.MoveStagedFile(req.StagedPath, dropDir, req.Name)
		if err != nil {
			return native.FileDropResult{}, err
		}
		dropped <- struct {
			req  native.FileDropRequest
			body []byte
		}{req: req, body: b}
		return native.FileDropResult{
			Name:   finalName,
			Path:   dest,
			Target: dest,
			Mode:   "explorer_folder",
		}, nil
	}

	serverMessages := make(chan map[string]any, 32)
	controlConn := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_, _, _ = conn.ReadMessage() // register
		_ = conn.WriteJSON(map[string]string{"t": "registered"})
		controlConn <- conn
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var incoming map[string]any
			if json.Unmarshal(data, &incoming) == nil {
				serverMessages <- incoming
			}
		}
	}))
	defer server.Close()

	base, _ := url.Parse(server.URL)
	client := &Client{base: base, http: server.Client(), session: "s", username: "u"}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	// Start with AutoAllow=false so we verify unapproved sessions cannot read/write clipboard or drop files.
	host, err := client.StartHost(ctx, HostOptions{ID: "pc-xfer", Name: "Xfer PC", Width: 1920, Height: 1080, AutoAllow: false})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Stop()

	conn := <-controlConn
	_ = conn.WriteJSON(map[string]any{"t": "start"})
	_ = conn.WriteJSON(map[string]any{"t": "clip", "a": "set", "text": "BLOCKED"})
	_ = conn.WriteJSON(map[string]any{"t": "file", "name": "blocked.txt", "data": base64.StdEncoding.EncodeToString([]byte("no"))})
	time.Sleep(120 * time.Millisecond)

	clipMu.Lock()
	gotBlocked := clipVal
	clipMu.Unlock()
	if gotBlocked != "" || host.Dropped() < 2 {
		t.Fatalf("unapproved clip/file must be dropped: clip=%q dropped=%d", gotBlocked, host.Dropped())
	}

	if err := host.Allow(true); err != nil {
		t.Fatal(err)
	}
	// Let watchClipboard observe initial baseline sequence.
	time.Sleep(420 * time.Millisecond)

	// 1. Controller -> Host clipboard set + get.
	_ = conn.WriteJSON(map[string]any{"t": "clip", "a": "set", "text": "本地复制的中文123"})
	_ = conn.WriteJSON(map[string]any{"t": "clip", "a": "get"})

	waitMsg := func(wantT, wantA string) map[string]any {
		deadline := time.After(3 * time.Second)
		for {
			select {
			case m := <-serverMessages:
				if strVal(m["t"]) == wantT && (wantA == "" || strVal(m["a"]) == wantA) {
					return m
				}
			case <-deadline:
				t.Fatalf("timeout waiting for %s/%s", wantT, wantA)
			}
		}
	}

	valMsg := waitMsg("clip", "value")
	if strVal(valMsg["text"]) != "本地复制的中文123" {
		t.Fatalf("clip get mismatch: %+v", valMsg)
	}

	// 2. Host -> Controller automatic clipboard push when user copies on remote PC.
	clipMu.Lock()
	clipVal = "远端复制的新内容ABC"
	clipSeq.Add(1)
	clipMu.Unlock()

	autoMsg := waitMsg("clip", "value")
	if strVal(autoMsg["text"]) != "远端复制的新内容ABC" || autoMsg["auto"] != true {
		t.Fatalf("auto clip push mismatch: %+v", autoMsg)
	}

	// 3. Multi-chunk targeted file drop at (x=0.35, y=0.62).
	payload := []byte("Hello targeted multi-chunk file drop 拖放落点测试!")
	part1 := base64.StdEncoding.EncodeToString(payload[:18])
	part2 := base64.StdEncoding.EncodeToString(payload[18:])
	_ = conn.WriteJSON(map[string]any{
		"t": "file", "a": "begin", "id": "f-101", "name": `..\报告:2026.txt`,
		"size": len(payload), "x": 0.35, "y": 0.62, "targeted": true,
	})
	_ = conn.WriteJSON(map[string]any{"t": "file", "a": "chunk", "id": "f-101", "data": part1})
	_ = conn.WriteJSON(map[string]any{"t": "file", "a": "chunk", "id": "f-101", "data": part2})
	_ = conn.WriteJSON(map[string]any{"t": "file", "a": "end", "id": "f-101"})

	savedMsg := waitMsg("file", "saved")
	if strVal(savedMsg["id"]) != "f-101" || strVal(savedMsg["name"]) != "报告_2026.txt" || strVal(savedMsg["mode"]) != "explorer_folder" {
		t.Fatalf("file saved ack mismatch: %+v", savedMsg)
	}
	gotDrop := <-dropped
	if !gotDrop.req.Targeted || gotDrop.req.X != 0.35 || gotDrop.req.Y != 0.62 || string(gotDrop.body) != string(payload) {
		t.Fatalf("dropped file mismatch: req=%+v body=%q", gotDrop.req, gotDrop.body)
	}
	if _, err := os.Stat(filepath.Join(dropDir, "报告_2026.txt")); err != nil {
		t.Fatalf("delivered file missing on disk: %v", err)
	}
}
