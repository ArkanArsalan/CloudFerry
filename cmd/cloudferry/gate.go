package main

import (
	"context"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// maxConcurrentSyncs is how many pairs may run a sync at the same moment.
// It only spreads the load (many pairs at start-up); each pair still syncs
// exactly as before.
const maxConcurrentSyncs = 2

// gatedEngine runs at most cap(sem) syncs at a time across all pairs. A pair
// waiting for its turn shows as syncing; cancelling the context ends the wait
// without a run.
type gatedEngine struct {
	engine.Engine
	sem chan struct{}
}

func (g gatedEngine) Sync(ctx context.Context, req engine.Request) (engine.Result, error) {
	select {
	case g.sem <- struct{}{}:
		defer func() { <-g.sem }()
	case <-ctx.Done():
		return engine.Result{}, ctx.Err()
	}
	return g.Engine.Sync(ctx, req)
}
