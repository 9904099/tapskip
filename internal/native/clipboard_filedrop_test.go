package native

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeFileNameAndUniqueDest(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"../../etc/passwd", "passwd"},
		{`C:\fakepath\报告:2026*.pdf `, "报告_2026_.pdf"},
		{"CON.txt", "_CON.txt"},
		{"...", "dropped-file"},
		{"", "dropped-file"},
	}
	for _, tc := range cases {
		if got := SanitizeFileName(tc.in); got != tc.want {
			t.Fatalf("SanitizeFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	dir := t.TempDir()
	staged1 := filepath.Join(dir, "s1.part")
	if err := os.WriteFile(staged1, []byte("alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	destDir := filepath.Join(dir, "dest")
	p1, n1, err := MoveStagedFile(staged1, destDir, "测试文档.txt")
	if err != nil {
		t.Fatal(err)
	}
	if n1 != "测试文档.txt" || filepath.Base(p1) != "测试文档.txt" {
		t.Fatalf("first move got (%q, %q)", p1, n1)
	}

	staged2 := filepath.Join(dir, "s2.part")
	if err := os.WriteFile(staged2, []byte("beta"), 0o600); err != nil {
		t.Fatal(err)
	}
	p2, n2, err := MoveStagedFile(staged2, destDir, "测试文档.txt")
	if err != nil {
		t.Fatal(err)
	}
	if n2 != "测试文档 (1).txt" {
		t.Fatalf("collision rename got %q, want 测试文档 (1).txt", n2)
	}
	b1, _ := os.ReadFile(p1)
	b2, _ := os.ReadFile(p2)
	if string(b1) != "alpha" || string(b2) != "beta" {
		t.Fatalf("contents clobbered: %q vs %q", b1, b2)
	}
}

func TestClipboardNormalizeAndHooks(t *testing.T) {
	var stored string
	oldGet, oldSet := ClipboardGetHook, ClipboardSetHook
	t.Cleanup(func() {
		ClipboardGetHook = oldGet
		ClipboardSetHook = oldSet
	})
	ClipboardGetHook = func() (string, error) { return stored, nil }
	ClipboardSetHook = func(text string) error { stored = text; return nil }

	seq0 := ClipboardSeq()
	if err := SetClipboardText("第一行\r\n第二行\r第三行"); err != nil {
		t.Fatal(err)
	}
	if ClipboardSeq() == seq0 {
		t.Fatal("ClipboardSeq did not advance after SetClipboardText")
	}
	got, err := GetClipboardText()
	if err != nil {
		t.Fatal(err)
	}
	if got != "第一行\n第二行\n第三行" {
		t.Fatalf("GetClipboardText = %q", got)
	}
	big := strings.Repeat("中", MaxClipboardBytes)
	norm := NormalizeClipboardText(big)
	if len(norm) > MaxClipboardBytes {
		t.Fatalf("oversized clipboard not bounded: %d", len(norm))
	}
}
