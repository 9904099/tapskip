package main

import (
	"errors"
	"sync"
	"time"
)

const (
	// 手持 Wi-Fi 漫游扫描常见 200~450ms 瞬时抖动，而 Android screenrecord 关键帧间隔长达 10s；
	// 放宽至 1.5s / 128 帧可在内网抖动后几毫秒内排空积压，避免动辄丢弃整段 GOP 造成数秒卡顿。
	maxQueuedVideoAge   = 1500 * time.Millisecond
	maxQueuedVideoBytes = 4 << 20
	maxQueuedVideoCount = 128
)

var videoResetFrame = buildFrame(1, []byte(`{"t":"video-reset"}`))

type queuedVideo struct {
	wire []byte
	at   time.Time
}

type videoQueue struct {
	mu      sync.Mutex
	pending []queuedVideo
	bytes   int
	wake    chan struct{}
	needKey bool
}

func (q *videoQueue) discard() {
	q.pending = nil
	q.bytes = 0
	q.needKey = true
}

func (q *videoQueue) reset() {
	q.mu.Lock()
	q.discard()
	q.mu.Unlock()
}

func (q *videoQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// wire is immutable and can be shared by every viewer of this device.
func (q *videoQueue) push(wire []byte, key bool, now time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == maxQueuedVideoCount || q.bytes+len(wire)+len(videoResetFrame) > maxQueuedVideoBytes ||
		(len(q.pending) > 0 && now.Sub(q.pending[0].at) > maxQueuedVideoAge) {
		q.discard()
	}
	if len(wire)+len(videoResetFrame) > maxQueuedVideoBytes || (q.needKey && !key) {
		return false
	}
	if q.needKey {
		// Reset and keyframe share one queue item so there is no interleaving
		// with older video. Old viewers ignore the JSON message.
		payload := make([]byte, 0, len(videoResetFrame)+len(wire))
		wire = append(append(payload, videoResetFrame...), wire...)
		q.needKey = false
	}
	q.pending = append(q.pending, queuedVideo{wire: wire, at: now})
	q.bytes += len(wire)
	q.signal()
	return true
}

func (q *videoQueue) pop(now time.Time) []byte {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return nil
	}
	if now.Sub(q.pending[0].at) > maxQueuedVideoAge {
		q.discard()
		return nil
	}
	frame := q.pending[0]
	q.pending[0] = queuedVideo{}
	q.pending = q.pending[1:]
	q.bytes -= len(frame.wire)
	if len(q.pending) > 0 {
		q.signal()
	}
	return frame.wire
}

func (w *WSConn) sendVideo(wire []byte, key bool, now time.Time) error {
	if w.isClosed() {
		return errors.New("connection closed")
	}
	w.video.push(wire, key, now)
	return nil
}
