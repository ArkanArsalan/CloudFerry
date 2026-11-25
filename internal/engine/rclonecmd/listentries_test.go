package rclonecmd

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestListEntriesParsesLsjson(t *testing.T) {
	e := newFake(t, scenario{Stdout: `[{"Path":"a","Name":"a","Size":-1,"ModTime":"2026-01-02T03:04:05.5Z","IsDir":true},` +
		`{"Path":"b.txt","Name":"b.txt","Size":12,"ModTime":"2026-02-03T04:05:06Z","IsDir":false}]`})
	got, err := e.runner.ListEntries(context.Background(), "icl:Fedora Link")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].IsDir || got[0].Name != "a" || got[0].Size != -1 || got[1].Size != 12 || got[1].ModTime.Year() != 2026 {
		t.Fatalf("got %+v", got)
	}
	args, _ := e.dumped()
	if !slices.Contains(args, "lsjson") || !slices.Contains(args, "icl:Fedora Link") {
		t.Errorf("args %v", args)
	}
	for _, bad := range []string{"-R", "--recursive", "copy", "sync", "move", "delete", "purge", "copyto", "bisync"} {
		if slices.Contains(args, bad) {
			t.Errorf("read-only listing passed %q: %v", bad, args)
		}
	}
}

func TestListEntriesNotFoundAndFailure(t *testing.T) {
	e := newFake(t, scenario{Exit: 3, Lines: []string{"directory not found"}})
	if _, err := e.runner.ListEntries(context.Background(), "icl:nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("exit 3: %v", err)
	}
	e = newFake(t, scenario{Exit: 1, Lines: []string{"boom from rclone"}})
	if _, err := e.runner.ListEntries(context.Background(), "icl:x"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("exit 1: %v", err)
	}
}

func TestListEntriesRejectsBadDest(t *testing.T) {
	e := newFake(t, scenario{})
	for _, d := range []string{"", "--config=/x"} {
		if _, err := e.runner.ListEntries(context.Background(), d); err == nil {
			t.Errorf("dest %q accepted", d)
		}
	}
}
