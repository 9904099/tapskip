package lab

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type scenario struct {
	*testing.T
	e     *Engine
	clock time.Time
	s     State
}

func setup(t *testing.T) *scenario {
	l := &scenario{T: t, e: New(), clock: time.Unix(2000, 0)}
	l.e.now = func() time.Time { return l.clock }
	l.command(Command{Action: "read"}, true)
	return l
}

func (l *scenario) command(c Command, ok bool) {
	l.Helper()
	c.Revision = l.s.Revision
	b, _ := json.Marshal(c)
	var r Result
	if json.Unmarshal([]byte(l.e.Dispatch(string(b))), &r) != nil || (r.Error == "") != ok {
		l.Fatalf("%+v -> %+v", c, r)
	}
	if !ok && r.State != l.s {
		l.Fatal("unexpected state change")
	}
	l.s = r.State
}
func (l *scenario) do(actor, action, phase string) {
	l.Helper()
	l.command(Command{Actor: actor, Action: action}, true)
	if l.s.Phase != phase {
		l.Fatalf("%s got %+v, want %s", action, l.s, phase)
	}
}
func (l *scenario) begin(id, direction string) {
	l.Helper()
	l.command(Command{Actor: "controller", Action: "start", Peer: id, Direction: direction}, true)
	l.do("host", "allow-view", "loading")
	l.do("board", "frame", "view")
}

func TestExchange(t *testing.T) {
	l := setup(t)
	for i, dir := range []string{"out", "in"} {
		l.begin("phone", dir)
		if l.s.ID != i+1 || l.s.Note != "" || l.s.Hits != 0 {
			t.Fatal(l.s)
		}
		l.command(Command{Actor: "controller", Action: "tile", Tile: 4}, false)
		l.do("controller", "request", "requested")
		l.command(Command{Actor: "controller", Action: "grant"}, false)
		l.do("host", "grant", "control")
		l.command(Command{Actor: "controller", Action: "note", Text: "TapSkip 测试"}, true)
		l.command(Command{Actor: "controller", Action: "tile", Tile: 5}, true)
		if l.s.Note != "TapSkip 测试" || l.s.Hits != 1 || l.s.Tile != 5 {
			t.Fatal(l.s)
		}
		l.command(Command{Actor: "controller", Action: "tile", Tile: 10}, false)
		l.command(Command{Actor: "controller", Action: "note", Text: strings.Repeat("文", 41)}, false)
		l.command(Command{Actor: "host", Action: "tile", Tile: 5}, false)
		l.do("host", "revoke", "view")
		l.command(Command{Actor: "controller", Action: "note", Text: "after"}, false)
		l.do("controller", "request", "requested")
		l.do("host", "revoke", "view")
		l.do("host", "stop", "ended")
		if l.s.Note != "" || l.s.Tile != 0 || l.s.StartedAt != 0 {
			t.Fatal(l.s)
		}
	}
	l.do("board", "home", "idle")
}

func TestConsentAndCapabilities(t *testing.T) {
	l := setup(t)
	for _, id := range []string{"unknown", "legacy"} {
		l.command(Command{Actor: "controller", Action: "start", Peer: id, Direction: "out"}, false)
	}
	l.command(Command{Actor: "controller", Action: "start", Peer: "phone", Direction: "other"}, false)
	l.command(Command{Actor: "controller", Action: "start", Peer: "studio", Direction: "in"}, true)
	l.command(Command{Actor: "controller", Action: "start", Peer: "phone", Direction: "out"}, false)
	l.command(Command{Actor: "controller", Action: "allow-view"}, false)
	l.command(Command{Actor: "controller", Action: "request"}, false)
	l.do("host", "decline", "ended")
	l.begin("tablet", "out")
	l.command(Command{Actor: "controller", Action: "request"}, false)
	l.do("controller", "stop", "ended")
	l.begin("tablet", "in")
	l.do("controller", "request", "requested")
	l.do("host", "grant", "control")
	l.do("board", "disconnect", "ended")
	if l.s.Reason != "disconnected" {
		t.Fatal(l.s)
	}
}

func TestTimeouts(t *testing.T) {
	l := setup(t)
	start := Command{Actor: "controller", Action: "start", Peer: "phone", Direction: "in"}
	l.command(start, true)
	l.do("controller", "stop", "ended")
	if l.s.Reason != "cancelled" {
		t.Fatal(l.s)
	}
	l.command(start, true)
	l.clock = l.clock.Add(time.Minute)
	l.do("", "read", "ended")
	if l.s.Reason != "expired" {
		t.Fatal(l.s)
	}
	l.command(start, true)
	l.do("host", "allow-view", "loading")
	l.clock = l.clock.Add(16 * time.Second)
	l.do("", "read", "ended")
	if l.s.Reason != "frame-timeout" {
		t.Fatal(l.s)
	}
	l.begin("phone", "out")
	l.do("controller", "request", "requested")
	l.clock = l.clock.Add(30 * time.Second)
	l.do("", "read", "view")
	l.command(Command{Actor: "host", Action: "grant"}, false)
}

func TestStaleAndConcurrent(t *testing.T) {
	l := setup(t)
	l.begin("phone", "out")
	l.do("controller", "request", "requested")
	grant, _ := json.Marshal(Command{Actor: "host", Action: "grant", Revision: l.s.Revision})
	finish := make(chan Result, 2)
	for range 2 {
		go func() { var r Result; _ = json.Unmarshal([]byte(l.e.Dispatch(string(grant))), &r); finish <- r }()
	}
	r1, r2 := <-finish, <-finish
	if (r1.Error == "") == (r2.Error == "") || r1.State != r2.State {
		t.Fatal(r1, r2)
	}
	l.do("", "read", "control")
	l.do("board", "disconnect", "ended")
	l.begin("phone", "in")
	l.do("controller", "request", "requested")
	for _, bad := range []string{string(grant), "{", strings.Repeat("x", 4097)} {
		var r Result
		if json.Unmarshal([]byte(l.e.Dispatch(bad)), &r) != nil || r.Error == "" || r.State != l.s {
			t.Fatal(r)
		}
	}
}
