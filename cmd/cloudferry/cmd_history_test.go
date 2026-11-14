package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
)

// A real in-process daemon (private rclone and temp dirs): a local edit that
// syncs shows up in the event stream and in the history.
func TestDaemonHistoryAndEvents(t *testing.T) {
	e := newTestEnv(t)
	e.linked(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ch, err := cl.Events(ctx, -1)
	if err != nil {
		t.Fatal(err)
	}
	first := <-ch
	var p api.Pair
	if first.Kind != "state" || first.Pair != "t" || json.Unmarshal(first.Data, &p) != nil || !p.Linked ||
		p.WebURL == "" || p.AuthHelp == "" {
		t.Fatalf("first event %+v, pair %+v: want a state event with the provider's web_url and auth_help", first, p)
	}

	e.put(t, e.local, "edit.txt", "hello")
	if code, _, errs := e.cf("sync", "t"); code != 0 {
		t.Fatalf("sync: %d %s", code, errs)
	}
	waitCond(t, "a sync entry and the upload in the history", func() bool {
		es, _, err := cl.History(history.Filter{Pair: "t"})
		if err != nil {
			return false
		}
		var synced, uploaded bool
		for _, h := range es {
			synced = synced || h.Kind == history.KindSync
			uploaded = uploaded || (h.Kind == history.KindTransfer && h.Op == "upload" && h.Path == "edit.txt")
		}
		return synced && uploaded
	})
	if es, _, err := cl.History(history.Filter{Kind: "transfer", Q: "EDIT.TXT"}); err != nil || len(es) == 0 {
		t.Errorf("history search: %v %v", es, err)
	}
	sawTransfer := false
	for !sawTransfer {
		select {
		case ev := <-ch:
			var td api.TransferData
			if ev.Kind == "transfer" && json.Unmarshal(ev.Data, &td) == nil && td.Op == "upload" && td.Path == "edit.txt" {
				sawTransfer = true
			}
		case <-ctx.Done():
			t.Fatal("no transfer event for edit.txt")
		}
	}
	if code, out, errs := e.cf("log", "--pair", "t", "edit"); code != 0 || !strings.Contains(out, "upload edit.txt") {
		t.Errorf("log: %d %q %q", code, out, errs)
	}
}

// /v1/conflicts lists a conflict only while its copy still exists.
func TestConflictsListOnlyExistingCopies(t *testing.T) {
	local := t.TempDir()
	hist, err := history.Open(filepath.Join(t.TempDir(), "history.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	for _, f := range []string{"a.conflict1.txt", "sub/b.conflict1.txt"} {
		if err := os.MkdirAll(filepath.Join(local, filepath.Dir(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(local, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := hist.Add(
		history.Entry{Time: now.Add(-3 * time.Minute), Pair: "t", Kind: history.KindConflict, Path: "a.txt", Message: "a.conflict1.txt"},
		history.Entry{Time: now.Add(-2 * time.Minute), Pair: "t", Kind: history.KindConflict, Path: "gone.txt", Message: "gone.conflict1.txt"},
		history.Entry{Time: now.Add(-1 * time.Minute), Pair: "t", Kind: history.KindConflict, Path: "sub/b.txt", Message: "sub/b.conflict1.txt"},
		history.Entry{Time: now, Pair: "other", Kind: history.KindConflict, Path: "o.txt", Message: "a.conflict1.txt"},
	); err != nil {
		t.Fatal(err)
	}
	b := &daemonBackend{ds: []*pairDaemon{{pair: config.Pair{Name: "t", Local: local}}, {pair: config.Pair{Name: "other", Local: t.TempDir()}}}, hist: hist}
	got, err := b.Conflicts("t")
	if err != nil || len(got) != 2 || got[0].Copy != "sub/b.conflict1.txt" || got[1].Copy != "a.conflict1.txt" || got[1].Path != "a.txt" {
		t.Fatalf("Conflicts = %+v, %v; want sub/b then a (gone.conflict1.txt omitted)", got, err)
	}
	if all, _ := b.Conflicts(""); len(all) != 2 {
		t.Errorf("the other pair's copy is not in its own folder, so all = %+v", all)
	}
}
