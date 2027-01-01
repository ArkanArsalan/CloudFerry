package units

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

func syncedUnits(f *fake) []string {
	var got []string
	for _, r := range f.reqs {
		got = append(got, filepath.Base(r.WorkDir))
	}
	return got
}

// Only limits a units run to the named units; empty is a full cycle; a forced
// run is always a full cycle; the inner engine never sees Only.
func TestOnlyTargetsUnits(t *testing.T) {
	e := newEnv(t, "A", "B", "C")
	e.units(t, "", on("A", ""), on("B", ""), on("C", ""), Unit{Folder: "Off", On: false, Linked: true})
	run := func(only []string, force bool) []string {
		f := &fake{}
		r := e.req
		r.Only, r.ForceDeletes = only, force
		if _, err := daemonLike(f, e.local).Sync(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		for _, q := range f.reqs {
			if q.Only != nil {
				t.Fatal("inner engine got Only")
			}
		}
		return syncedUnits(f)
	}
	if got := run([]string{"B"}, false); !reflect.DeepEqual(got, []string{FolderID("B")}) {
		t.Fatalf("only B: %v", got)
	}
	if got := run([]string{"", "C", "Off", "Unknown"}, false); !reflect.DeepEqual(got, []string{RootID, FolderID("C")}) {
		t.Fatalf("root and C (off/unknown skipped): %v", got)
	}
	want := []string{RootID, FolderID("A"), FolderID("B"), FolderID("C")}
	if got := run(nil, false); !reflect.DeepEqual(got, want) {
		t.Fatalf("full cycle: %v", got)
	}
	if got := run([]string{"A"}, true); !reflect.DeepEqual(got, want) {
		t.Fatalf("forced run must be a full cycle: %v", got)
	}
}

// A targeted unit that fails shows in the merged outcome, so the syncer does not ack.
func TestOnlyFailureInMergedOutcome(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", ""), on("B", ""))
	f := &fake{answer: func(r engine.Request) (engine.Result, error) {
		if filepath.Base(r.WorkDir) == FolderID("B") {
			return engine.Result{Outcome: engine.Retryable, Message: "x"}, nil
		}
		return engine.Result{}, nil
	}}
	e.req.Only = []string{"B"}
	res, _ := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if res.Outcome != engine.Retryable || len(f.reqs) != 1 {
		t.Fatalf("res %+v runs %d", res, len(f.reqs))
	}
}

// Whole mode ignores Only: the inner engine gets the request unchanged, and
// the rclone arguments do not depend on it.
func TestWholeModeIgnoresOnly(t *testing.T) {
	e := newEnv(t)
	f := &fake{}
	e.req.Only = []string{"A"}
	if _, err := daemonLike(f, e.local).Sync(context.Background(), e.req); err != nil {
		t.Fatal(err)
	}
	if len(f.reqs) != 1 || !reflect.DeepEqual(f.reqs[0], e.req) {
		t.Fatalf("request changed: %+v", f.reqs)
	}
	a := rclonecmd.Args(e.req, "/t", "")
	e.req.Only = nil
	if b := rclonecmd.Args(e.req, "/t", ""); !reflect.DeepEqual(a, b) {
		t.Fatalf("rclone args depend on Only:\n%v\n%v", a, b)
	}
}
