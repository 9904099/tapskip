package main

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"
)

func BenchmarkSnapshotDelivery(b *testing.B) {
	for _, delay := range []time.Duration{0, 500 * time.Microsecond} {
		b.Run(delay.String(), func(b *testing.B) {
			c := &WSConn{ctlQ: make(chan []byte, 1)}
			d := &Device{conn: c, Caps: []string{"snapshot"}}
			h := &Hub{devices: map[string]*Device{"d": d}}
			jpg := bytes.Repeat([]byte{0x38}, 32<<10)
			done := make(chan struct{})
			go func() {
				defer close(done)
				for range c.ctlQ {
					if delay > 0 {
						time.Sleep(delay)
					}
					h.setSnap("d", c, jpg)
				}
			}()
			defer func() {
				close(c.ctlQ)
				<-done
			}()
			b.ReportAllocs()
			for b.Loop() {
				h.mu.Lock()
				d.snap, d.snapAt, d.snapAsk, d.seen = nil, time.Time{}, time.Time{}, time.Now()
				h.mu.Unlock()
				if picture, _ := h.snapshotFresh(context.Background(), "d", time.Second); len(picture) != len(jpg) {
					b.Fatal("no picture returned")
				}
			}
		})
	}
}

func BenchmarkVideoFanout(b *testing.B) {
	for _, viewers := range []int{1, 8, 32} {
		b.Run(fmt.Sprint(viewers), func(b *testing.B) {
			source := &WSConn{}
			h := &Hub{devices: map[string]*Device{"d": {conn: source, accessUnits: true}},
				controls: make(map[*WSConn]*controlState)}
			for range viewers {
				c := &WSConn{video: videoQueue{wake: make(chan struct{}, 1)}}
				h.controls[c] = &controlState{device: "d"}
			}
			data := append([]byte{0, 0, 0, 1, 0x41, 0x80}, bytes.Repeat([]byte{0x83}, (64<<10)-6)...)
			b.ReportAllocs()
			for b.Loop() {
				h.pushVideo("d", source, data)
				now := time.Now()
				for c := range h.controls {
					if len(c.video.pop(now)) != len(data)+10 {
						b.Fatal("missing video frame")
					}
				}
			}
		})
	}
}

func BenchmarkStartCode64KiB(b *testing.B) {
	data := bytes.Repeat([]byte{0x83}, 64<<10)
	data = append(data, 0, 0, 0, 1)
	for b.Loop() {
		if at, width := startCode(data, 0); at != 64<<10 || width != 4 {
			b.Fatal(at, width)
		}
	}
}
