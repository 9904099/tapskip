package padrelay

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tapskip.local/client/internal/native"
)

const (
	maxIncomingFileBytes   = 512 << 20 // 512 MiB per transferred file
	maxConcurrentTransfers = 8
	clipboardPollInterval  = 350 * time.Millisecond
)

type incomingFile struct {
	id       string
	name     string
	path     string
	file     *os.File
	written  int64
	expected int64
	x        float64
	y        float64
	targeted bool
}

type queuedDelivery struct {
	id   string
	name string
	req  native.FileDropRequest
}

func boolVal(v any) bool {
	b, _ := v.(bool)
	return b
}

func hasCoord(m map[string]any) bool {
	_, okX := m["x"]
	_, okY := m["y"]
	return okX && okY
}

func (h *Host) handleClip(message map[string]any) {
	action := strings.ToLower(strings.TrimSpace(strVal(message["a"])))
	switch action {
	case "set":
		txt := native.NormalizeClipboardText(strVal(message["text"]))
		h.transferMu.Lock()
		h.lastSyncedClip = txt
		_ = native.SetClipboardText(txt)
		h.lastClipSeq = native.ClipboardSeq()
		h.transferMu.Unlock()
	case "get":
		txt, err := native.GetClipboardText()
		if err != nil {
			return
		}
		h.transferMu.Lock()
		h.lastSyncedClip = txt
		h.lastClipSeq = native.ClipboardSeq()
		h.transferMu.Unlock()
		_ = h.writeJSON(map[string]any{
			"t":    "clip",
			"a":    "value",
			"text": txt,
			"auto": boolVal(message["auto"]),
		})
	}
}

func (h *Host) watchClipboard() {
	ticker := time.NewTicker(clipboardPollInterval)
	defer ticker.Stop()

	initialized := false
	for {
		select {
		case <-h.done:
			return
		case <-ticker.C:
			if !h.Watching() || !h.Allowed() {
				initialized = false
				continue
			}
			seq := native.ClipboardSeq()
			h.transferMu.Lock()
			if !initialized {
				initialized = true
				h.lastClipSeq = seq
				h.transferMu.Unlock()
				continue
			}
			if seq == h.lastClipSeq {
				h.transferMu.Unlock()
				continue
			}
			h.lastClipSeq = seq
			txt, err := native.GetClipboardText()
			if err != nil || txt == "" || txt == h.lastSyncedClip {
				h.transferMu.Unlock()
				continue
			}
			h.lastSyncedClip = txt
			h.transferMu.Unlock()

			_ = h.writeJSON(map[string]any{
				"t":    "clip",
				"a":    "value",
				"text": txt,
				"auto": true,
			})
		}
	}
}

func (h *Host) ensureStageDirLocked() (string, error) {
	if h.stageDir != "" {
		return h.stageDir, nil
	}
	dir, err := os.MkdirTemp("", "tapskip-drop-*")
	if err != nil {
		return "", err
	}
	h.stageDir = dir
	return dir, nil
}

func (h *Host) abortAllFiles(removeDir bool) {
	h.transferMu.Lock()
	files := h.files
	h.files = nil
	dir := h.stageDir
	if removeDir {
		h.stageDir = ""
	}
	h.transferMu.Unlock()

	for _, f := range files {
		if f.file != nil {
			_ = f.file.Close()
		}
		if f.path != "" {
			_ = os.Remove(f.path)
		}
	}
	if removeDir && dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func (h *Host) sendFileAck(id, name, action string, extra map[string]any) {
	payload := map[string]any{
		"t":    "file",
		"a":    action,
		"name": name,
	}
	if id != "" {
		payload["id"] = id
	}
	for k, v := range extra {
		payload[k] = v
	}
	_ = h.writeJSON(payload)
}

func (h *Host) enqueueDelivery(item queuedDelivery) {
	select {
	case h.deliverCh <- item:
	case <-h.done:
		_ = os.Remove(item.req.StagedPath)
	}
}

func (h *Host) deliveryWorker() {
	for {
		select {
		case <-h.done:
			return
		case item := <-h.deliverCh:
			if !h.Allowed() {
				_ = os.Remove(item.req.StagedPath)
				continue
			}
			res, err := native.DeliverDroppedFile(item.req)
			if err != nil {
				_ = os.Remove(item.req.StagedPath)
				h.sendFileAck(item.id, item.name, "error", map[string]any{"msg": err.Error()})
				continue
			}
			h.sendFileAck(item.id, res.Name, "saved", map[string]any{
				"path":   res.Path,
				"target": res.Target,
				"mode":   res.Mode,
			})
		}
	}
}

func (h *Host) handleFile(message map[string]any) {
	action := strings.ToLower(strings.TrimSpace(strVal(message["a"])))
	id := strings.TrimSpace(strVal(message["id"]))
	name := native.SanitizeFileName(strVal(message["name"]))

	switch action {
	case "", "put":
		// Legacy / single-frame file upload: {t:"file", name, data, x?, y?, targeted?}
		rawB64 := strVal(message["data"])
		if int64(len(rawB64)) > maxIncomingFileBytes*4/3+16 {
			h.sendFileAck(id, name, "error", map[string]any{"msg": "文件超过大小上限 (512 MB)"})
			return
		}
		data, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			h.sendFileAck(id, name, "error", map[string]any{"msg": "文件数据不是有效 Base64"})
			return
		}
		h.transferMu.Lock()
		dir, err := h.ensureStageDirLocked()
		h.transferMu.Unlock()
		if err != nil {
			h.sendFileAck(id, name, "error", map[string]any{"msg": err.Error()})
			return
		}
		tmp, err := os.CreateTemp(dir, "single-*.part")
		if err != nil {
			h.sendFileAck(id, name, "error", map[string]any{"msg": err.Error()})
			return
		}
		tmpPath := tmp.Name()
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			h.sendFileAck(id, name, "error", map[string]any{"msg": err.Error()})
			return
		}
		_ = tmp.Close()
		targeted := boolVal(message["targeted"]) || hasCoord(message)
		h.enqueueDelivery(queuedDelivery{
			id:   id,
			name: name,
			req: native.FileDropRequest{
				StagedPath: tmpPath,
				Name:       name,
				X:          floatVal(message["x"]),
				Y:          floatVal(message["y"]),
				Targeted:   targeted,
			},
		})

	case "begin":
		if id == "" || len(id) > 128 {
			h.sendFileAck(id, name, "error", map[string]any{"msg": "无效的文件传输 ID"})
			return
		}
		size := int64(floatVal(message["size"]))
		if size > maxIncomingFileBytes {
			h.sendFileAck(id, name, "error", map[string]any{"msg": "文件超过大小上限 (512 MB)"})
			return
		}
		h.transferMu.Lock()
		if h.files == nil {
			h.files = make(map[string]*incomingFile)
		}
		if prev, exists := h.files[id]; exists {
			if prev.file != nil {
				_ = prev.file.Close()
			}
			_ = os.Remove(prev.path)
			delete(h.files, id)
		}
		if len(h.files) >= maxConcurrentTransfers {
			h.transferMu.Unlock()
			h.sendFileAck(id, name, "error", map[string]any{"msg": "并发传输文件过多"})
			return
		}
		dir, err := h.ensureStageDirLocked()
		if err != nil {
			h.transferMu.Unlock()
			h.sendFileAck(id, name, "error", map[string]any{"msg": err.Error()})
			return
		}
		tmp, err := os.CreateTemp(dir, "chunk-*.part")
		if err != nil {
			h.transferMu.Unlock()
			h.sendFileAck(id, name, "error", map[string]any{"msg": err.Error()})
			return
		}
		h.files[id] = &incomingFile{
			id:       id,
			name:     name,
			path:     filepath.Clean(tmp.Name()),
			file:     tmp,
			expected: size,
			x:        floatVal(message["x"]),
			y:        floatVal(message["y"]),
			targeted: boolVal(message["targeted"]) || hasCoord(message),
		}
		h.transferMu.Unlock()

	case "chunk":
		if id == "" {
			return
		}
		chunk, err := base64.StdEncoding.DecodeString(strVal(message["data"]))
		h.transferMu.Lock()
		f := h.files[id]
		if f == nil {
			h.transferMu.Unlock()
			return
		}
		if err != nil {
			delete(h.files, id)
			h.transferMu.Unlock()
			_ = f.file.Close()
			_ = os.Remove(f.path)
			h.sendFileAck(id, f.name, "error", map[string]any{"msg": "文件分片 Base64 解码失败"})
			return
		}
		if f.written+int64(len(chunk)) > maxIncomingFileBytes {
			delete(h.files, id)
			h.transferMu.Unlock()
			_ = f.file.Close()
			_ = os.Remove(f.path)
			h.sendFileAck(id, f.name, "error", map[string]any{"msg": "文件超过大小上限 (512 MB)"})
			return
		}
		_, writeErr := f.file.Write(chunk)
		if writeErr != nil {
			delete(h.files, id)
			h.transferMu.Unlock()
			_ = f.file.Close()
			_ = os.Remove(f.path)
			h.sendFileAck(id, f.name, "error", map[string]any{"msg": fmt.Sprintf("写入分片失败: %v", writeErr)})
			return
		}
		f.written += int64(len(chunk))
		written := f.written
		fname := f.name
		wantAck := boolVal(message["ack"])
		h.transferMu.Unlock()
		if wantAck {
			h.sendFileAck(id, fname, "ack", map[string]any{"written": written})
		}

	case "end":
		if id == "" {
			return
		}
		h.transferMu.Lock()
		f := h.files[id]
		if f != nil {
			delete(h.files, id)
		}
		h.transferMu.Unlock()
		if f == nil {
			return
		}
		closeErr := f.file.Close()
		if closeErr != nil {
			_ = os.Remove(f.path)
			h.sendFileAck(id, f.name, "error", map[string]any{"msg": closeErr.Error()})
			return
		}
		if f.expected > 0 && f.written != f.expected {
			_ = os.Remove(f.path)
			h.sendFileAck(id, f.name, "error", map[string]any{
				"msg": fmt.Sprintf("文件大小不完整 (%d/%d)", f.written, f.expected),
			})
			return
		}
		x, y, targeted := f.x, f.y, f.targeted
		if hasCoord(message) {
			x = floatVal(message["x"])
			y = floatVal(message["y"])
			targeted = true
		}
		if _, hasT := message["targeted"]; hasT {
			targeted = boolVal(message["targeted"])
		}
		h.enqueueDelivery(queuedDelivery{
			id:   id,
			name: f.name,
			req: native.FileDropRequest{
				StagedPath: f.path,
				Name:       f.name,
				X:          x,
				Y:          y,
				Targeted:   targeted,
			},
		})

	case "abort":
		if id == "" {
			return
		}
		h.transferMu.Lock()
		f := h.files[id]
		if f != nil {
			delete(h.files, id)
		}
		h.transferMu.Unlock()
		if f != nil {
			if f.file != nil {
				_ = f.file.Close()
			}
			_ = os.Remove(f.path)
		}
	}
}

var _ = errors.New
