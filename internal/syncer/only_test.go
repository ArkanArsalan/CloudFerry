package syncer

import (
	"reflect"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

func appendAll(t *testing.T, j *journal.Journal, es ...journal.Entry) {
	t.Helper()
	for _, e := range es {
		e.Time = time.Now()
		if _, err := j.Append(e); err != nil {
			t.Fatal(err)
		}
	}
}

// Only is derived from every entry up to the mark (D-041).
func TestOnlyFromJournal(t *testing.T) {
	cases := []struct {
		name string
		es   []journal.Entry
		want []string
	}{
		{"root file", []journal.Entry{{Op: journal.OpWrite, Path: "a.txt"}}, []string{""}},
		{"folder file", []journal.Entry{{Op: journal.OpWrite, Path: "Work/x/y.txt"}}, []string{"Work"}},
		{"two folders and root", []journal.Entry{{Op: journal.OpWrite, Path: "B/f"}, {Op: journal.OpCreate, Path: "A/f"}, {Op: journal.OpWrite, Path: "r"}}, []string{"", "A", "B"}},
		{"cross-folder rename", []journal.Entry{{Op: journal.OpRename, Path: "B/f", OldPath: "A/f"}}, []string{"A", "B"}},
		{"top-level folder removed", []journal.Entry{{Op: journal.OpRemove, Path: "Gone", IsDir: true}}, []string{"", "Gone"}},
		{"overflow means all", []journal.Entry{{Op: journal.OpWrite, Path: "A/f"}, {Op: journal.OpOverflow}}, nil},
		{"nothing pending", nil, nil},
	}
	for _, c := range cases {
		j := openJournal(t)
		appendAll(t, j, c.es...)
		if got := onlyFor(j, j.Mark()); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	// An entry after the mark is not part of this run.
	j := openJournal(t)
	appendAll(t, j, journal.Entry{Op: journal.OpWrite, Path: "A/f"})
	m := j.Mark()
	appendAll(t, j, journal.Entry{Op: journal.OpOverflow})
	if got := onlyFor(j, m); !reflect.DeepEqual(got, []string{"A"}) {
		t.Errorf("after mark: %v", got)
	}
}

// Changes make a targeted run; start-up, poll and SyncNow are full cycles.
func TestTargetedOnlyForChangesFullOtherwise(t *testing.T) {
	cfg := baseCfg()
	cfg.PollInterval = 600 * time.Millisecond
	r := newRig(t, cfg, &fakeEngine{})
	waitFor(t, "start sync", 2*time.Second, func() bool { return r.eng.count() == 1 })
	if o := r.eng.call(0).req.Only; o != nil {
		t.Fatalf("start-up sync must be a full cycle, Only=%v", o)
	}
	r.send("Work/a.txt")
	waitFor(t, "change sync", 2*time.Second, func() bool { return r.eng.count() == 2 })
	if o := r.eng.call(1).req.Only; !reflect.DeepEqual(o, []string{"Work"}) {
		t.Fatalf("change sync Only=%v", o)
	}
	r.s.SyncNow()
	waitFor(t, "sync now", 2*time.Second, func() bool { return r.eng.count() == 3 })
	if c := r.eng.call(2); c.req.Only != nil || c.req.ForceDeletes {
		t.Fatalf("sync now must be a full cycle: %+v", c.req)
	}
	waitFor(t, "poll", 3*time.Second, func() bool { return r.eng.count() >= 4 })
	if o := r.eng.call(3).req.Only; o != nil {
		t.Fatalf("poll must be a full cycle, Only=%v", o)
	}
}

// A failed targeted run is not acked; the retry (backoff) is a full cycle and
// is what finally acks the entries.
func TestTargetedFailureNotAckedRetryFull(t *testing.T) {
	eng := &fakeEngine{script: []engine.Result{{}, {Outcome: engine.Retryable, Message: "folder Work: boom"}}}
	r := newRig(t, baseCfg(), eng)
	waitFor(t, "start sync", 2*time.Second, func() bool { return eng.count() == 1 })
	r.ev <- watcher.Event{Op: watcher.OpWrite, Path: "Work/a.txt", Time: time.Now()}
	waitFor(t, "targeted run", 2*time.Second, func() bool { return eng.count() == 2 })
	if o := eng.call(1).req.Only; !reflect.DeepEqual(o, []string{"Work"}) {
		t.Fatalf("Only=%v", o)
	}
	waitFor(t, "backoff", 2*time.Second, func() bool { return r.s.Status().State == StateBackoff })
	if n := r.j.PendingCount(); n != 1 {
		t.Fatalf("failed targeted run acked the journal: pending %d", n)
	}
	waitFor(t, "retry", 2*time.Second, func() bool { return eng.count() == 3 })
	if o := eng.call(2).req.Only; o != nil {
		t.Fatalf("retry must be a full cycle, Only=%v", o)
	}
	waitFor(t, "acked", 2*time.Second, func() bool { return r.j.PendingCount() == 0 })
}
