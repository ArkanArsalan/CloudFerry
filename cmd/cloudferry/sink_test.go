package main

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/history"
	"github.com/ArkanArsalan/CloudFerry/internal/ipc"
)

func TestStoreNeverBlocks(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := history.Open(filepath.Join(t.TempDir(), "h.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	s := newEventSink(ipc.NewHub(), h, log) // no worker: the queue only fills up
	done := make(chan struct{})
	go func() {
		for i := 0; i < historyQueue+50; i++ {
			s.store(history.Entry{Time: time.Now(), Pair: "p", Kind: history.KindConflict})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("store blocked on a full queue")
	}
	if s.drops.Load() != 50 {
		t.Fatalf("drops = %d, want 50", s.drops.Load())
	}
}
