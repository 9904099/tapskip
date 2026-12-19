package main

import (
	"bytes"
	"testing"
	"time"
)

func packNALs(units ...[]byte) []byte {
	var packet []byte
	for _, unit := range units {
		packet = append(packet, annexBStart...)
		packet = append(packet, unit...)
	}
	return packet
}

func TestAnnexBStreamRetainsAllSlicesAcrossReads(t *testing.T) {
	sps := []byte{0x67, 0x42}
	pps := []byte{0x68, 0xc0}
	first := append([]byte{0x65, 0x80}, bytes.Repeat([]byte{0x3f}, 50<<10)...)
	second := []byte{0x65, 0x40, 0x11}
	key := packNALs(sps, pps, first, second)
	stream := append(append([]byte(nil), key...), packNALs([]byte{0x41, 0x80, 0x94})...)
	for _, fragment := range []int{1, 7, 16384, len(stream)} {
		var reader annexBStream
		var parsed [][]byte
		for at := 0; at < len(stream); at += fragment {
			units, overflow := reader.feed(stream[at:min(len(stream), at+fragment)])
			if overflow {
				t.Fatal("unexpected access unit overflow")
			}
			parsed = append(parsed, units...)
		}
		if len(parsed) != 1 || !bytes.Equal(parsed[0], key) {
			t.Fatalf("fragment=%d: expected one complete multi-slice IDR", fragment)
		}
		var device Device
		data, idr, _ := device.acceptVideo(parsed[0], time.Now())
		if !idr || !bytes.Equal(data, key) || !bytes.Equal(device.keyframe, key) {
			t.Fatalf("fragment=%d: cache did not retain the complete IDR", fragment)
		}
	}
}

func TestStartCodeKeepsThreeAndFourByteBoundaryRules(t *testing.T) {
	for _, tc := range []struct {
		data        []byte
		from, at, n int
	}{
		{nil, 0, -1, 0},
		{[]byte{0, 0}, 0, -1, 0},
		{[]byte{0, 0, 1}, 1, -1, 0},
		{[]byte{0, 0, 1, 0, 0, 0, 1}, 0, 0, 3},
		{[]byte{0, 0, 1, 0, 0, 0, 1}, 3, 3, 4},
		{[]byte{0, 0, 0, 1}, 1, 1, 3},
		{[]byte{0, 0, 0, 0, 1}, 0, 1, 4},
		{[]byte{0, 0, 3, 1, 0, 0, 1}, 0, 4, 3},
	} {
		at, n := startCode(tc.data, tc.from)
		if at != tc.at || n != tc.n {
			t.Errorf("startCode(%x, %d) = (%d, %d), want (%d, %d)", tc.data, tc.from, at, n, tc.at, tc.n)
		}
	}
}

func TestStreamResetsWhenParametersChange(t *testing.T) {
	var d Device
	start := time.Now()
	sps, pps, idr := []byte{0x67, 0x42}, []byte{0x68, 0xc0}, []byte{0x65, 0x80}
	if _, key, _ := d.acceptVideo(packNALs(sps, pps, idr), start); !key {
		t.Fatal("expected cacheable IDR")
	}
	data, key, changed := d.acceptVideo(packNALs([]byte{0x67, 0x43}, idr), start)
	if !changed || key || len(data) != 0 || len(d.keyframe) != 0 {
		t.Fatal("an old PPS or cached IDR crossed the encoder change")
	}
	if _, key, _ := d.acceptVideo(packNALs(pps, idr), start); !key {
		t.Fatal("matching parameters should permit a new IDR")
	}
}

func TestVideoQueueRecoversAtFreshCompleteKeyframe(t *testing.T) {
	start := time.Now()
	queue := videoQueue{wake: make(chan struct{}, 1)}
	delta := []byte("old")
	key := []byte("new-keyframe")
	for range maxQueuedVideoCount {
		if !queue.push(buildFrame(2, delta), false, start) {
			t.Fatal("unexpected early overflow")
		}
	}
	if queue.push(buildFrame(2, delta), false, start) || len(queue.pending) != 0 {
		t.Fatal("overflow did not discard the stale queue")
	}
	if !queue.push(buildFrame(2, key), true, start) {
		t.Fatal("new IDR should recover an empty queue")
	}
	got := queue.pop(start)
	want := append(buildFrame(1, []byte(`{"t":"video-reset"}`)), buildFrame(2, key)...)
	if !bytes.Equal(got, want) || len(queue.pending) != 0 {
		t.Fatal("the reset and new IDR must precede fresh video")
	}
	queue.push(buildFrame(2, delta), false, start)
	if got := queue.pop(start.Add(maxQueuedVideoAge + time.Millisecond)); got != nil {
		t.Fatal("stale queued video crossed the age limit")
	}
}
