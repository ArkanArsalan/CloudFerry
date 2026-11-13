package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrashCommands(t *testing.T) {
	e := newTestEnv(t)
	trashed := filepath.Join(e.root, "xd", "cloudferry", "trash", "t", "20240101T000000Z-1", "a.txt")
	if err := os.MkdirAll(filepath.Dir(trashed), 0o755); err != nil {
		t.Fatal(err)
	}
	e.put(t, filepath.Dir(trashed), "a.txt", "x")

	var o, er strings.Builder
	for _, tc := range [][]string{
		{"trash", "bogus"},
		{"trash", "restore", "--config", e.cfg, "t"},
	} {
		o.Reset()
		er.Reset()
		if code := run(tc, &o, &er); code != 2 {
			t.Errorf("%v: exit %d, want 2 (%s)", tc, code, er.String())
		}
	}

	old := stdin
	stdin = strings.NewReader("n\n")
	t.Cleanup(func() { stdin = old })
	o.Reset()
	if code := run([]string{"trash", "empty", "--config", e.cfg, "t"}, &o, &er); code != 0 {
		t.Fatalf("empty: exit %d", code)
	}
	if !strings.Contains(o.String(), "Permanently delete 1 files") {
		t.Errorf("no prompt: %q", o.String())
	}
	if _, err := os.Stat(trashed); err != nil {
		t.Errorf("trash was emptied despite answering n: %v", err)
	}
}
