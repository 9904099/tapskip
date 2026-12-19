package main

import (
	"testing"
	"time"
)

func TestInitialQuality(t *testing.T) {
	for _, v := range []map[string]any{
		nil, {"level": "low"}, {"level": "low", "max": "720"},
		{"level": "mid", "max": 720.5}, {"level": "other", "max": 720.0},
	} {
		if initialQuality(v) != nil {
			t.Fatal("accepted invalid initial preset", v)
		}
	}
	for _, size := range []float64{540, 720, 1080, 1280} {
		for _, level := range []string{"low", "mid", "high"} {
			got := initialQuality(map[string]any{"level": level, "max": size})
			if got["t"] != "quality" || got["level"] != level || got["max"] != int(size) {
				t.Fatal(got)
			}
		}
	}
}

func TestColdStartRecovery(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name                       string
		key, watch, replaced, past bool
		want                       int
	}{
		{"silent", false, true, false, false, 1},
		{"fresh IDR", true, true, false, false, 0},
		{"detached", false, false, false, false, 0},
		{"device replaced", false, true, true, false, 0},
		{"later cold start", false, true, false, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &WSConn{ctlQ: make(chan []byte, 2), done: make(chan struct{})}
			d := &Device{conn: c, coldStart: now}
			h := &Hub{devices: map[string]*Device{"d": d}, controls: map[*WSConn]*controlState{}}
			if tc.key {
				d.lastKey = now.Add(time.Millisecond)
			}
			if tc.watch {
				h.controls[c] = &controlState{device: "d"}
			}
			if tc.replaced {
				h.devices["d"] = &Device{}
			}
			if tc.past {
				d.coldStart = now.Add(time.Millisecond)
			}
			h.checkColdStart("d", d, now)
			if len(c.ctlQ) != tc.want {
				t.Fatalf("expected %d sync requests, got %d", tc.want, len(c.ctlQ))
			}
		})
	}
}
