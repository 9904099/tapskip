package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHostIdentity(t *testing.T) {
	cases := []struct{ in, id, name string }{
		{"DESKTOP-01", "pc-DESKTOP-01", "DESKTOP-01"},
		{"  my pc  ", "pc-my-pc", "my pc"},
		{"", "pc-windows-pc", "windows-pc"},
		{"办公室电脑", "pc-办公室电脑", "办公室电脑"},
		{"a/b:c", "pc-a-b-c", "a/b:c"},
	}
	for _, c := range cases {
		id, name := hostIdentity(c.in)
		if id != c.id || name != c.name {
			t.Errorf("hostIdentity(%q) = %q, %q; want %q, %q", c.in, id, name, c.id, c.name)
		}
	}
	id, _ := hostIdentity(strings.Repeat("电", 40))
	if len(id) > 64 || !utf8.ValidString(id) {
		t.Fatalf("long id must be truncated on a rune boundary: %q (%d)", id, len(id))
	}
}

func TestMergeArgs(t *testing.T) {
	got := mergeArgs("--foo --disable-renderer-backgrounding", webviewArgs)
	if strings.Count(got, "--disable-renderer-backgrounding") != 1 || !strings.HasPrefix(got, "--foo ") ||
		!strings.Contains(got, "--disable-background-timer-throttling") {
		t.Fatalf("unexpected merge: %q", got)
	}
	if mergeArgs("", "") != "" {
		t.Fatal("empty merge")
	}
}
