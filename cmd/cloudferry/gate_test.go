package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

type slowEngine struct {
	engine.Engine
	cur, max atomic.Int32
}

func (e *slowEngine) Sync(ctx context.Context, req engine.Request) (engine.Result, error) {
	n := e.cur.Add(1)
	for {
		m := e.max.Load()
		if n <= m || e.max.CompareAndSwap(m, n) {
			break
		}
	}
	time.Sleep(20 * time.Millisecond)
	e.cur.Add(-1)
	return engine.Result{Outcome: engine.OK}, nil
}

func TestGatedEngineLimitsConcurrentSyncs(t *testing.T) {
	inner := &slowEngine{}
	g := gatedEngine{inner, make(chan struct{}, maxConcurrentSyncs)}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res, err := g.Sync(context.Background(), engine.Request{}); err != nil || res.Outcome != engine.OK {
				t.Errorf("Sync = %v, %v", res, err)
			}
		}()
	}
	wg.Wait()
	if m := inner.max.Load(); m != maxConcurrentSyncs {
		t.Fatalf("max concurrent syncs = %d, want %d", m, maxConcurrentSyncs)
	}
}

func TestGatedEngineCancelWhileWaiting(t *testing.T) {
	inner := &slowEngine{}
	g := gatedEngine{inner, make(chan struct{}, 1)}
	g.sem <- struct{}{} // the only slot is taken
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.Sync(ctx, engine.Request{}); err == nil {
		t.Fatal("expected the context error")
	}
	if inner.max.Load() != 0 {
		t.Fatal("the engine must not run after cancel")
	}
}
