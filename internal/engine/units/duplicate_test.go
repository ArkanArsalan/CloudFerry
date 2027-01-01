package units

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

const dupWhy = `two items named "x.txt" are in the same Google Drive folder. Rename one there, then sync or check this folder again. Until then it stays stopped.`

func TestDuplicateNamesStopsOnlyItsFolder(t *testing.T) {
	e := newEnv(t, "Dup", "Other")
	e.units(t, "", on("Dup", ""), on("Other", ""))
	dup := true
	f := &fake{answer: func(r engine.Request) (engine.Result, error) {
		if dup && strings.HasSuffix(r.Dest, "/Dup") {
			return engine.Result{Outcome: engine.DuplicateNames, Message: dupWhy, Copied: 2,
				Conflicts: []string{"c.txt"}, Transfers: []engine.Transfer{{Op: engine.OpDownload, Path: "x.txt"}}}, nil
		}
		return engine.Result{Outcome: engine.OK}, nil
	}}
	run := func(req engine.Request) (engine.Result, []string) {
		t.Helper()
		f.reqs = nil
		res, err := daemonLike(f, e.local).Sync(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		var ran []string
		for _, r := range f.reqs {
			if r.ForceDeletes {
				t.Fatalf("forced: %+v", r)
			}
			ran = append(ran, strings.TrimPrefix(r.Dest, "remote:Pair"))
		}
		return res, ran
	}
	res, ran := run(e.req)
	if res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 1 || res.Blocked[0].Folder != "Dup" ||
		res.Blocked[0].Outcome != engine.DuplicateNames || res.Blocked[0].Reason != dupWhy ||
		res.Message != "folder Dup needs you: "+dupWhy {
		t.Fatalf("%+v", res)
	}
	if res.Copied != 2 || len(res.Conflicts) != 1 || res.Conflicts[0] != "Dup/c.txt" || len(res.Transfers) != 1 || len(ran) != 3 {
		t.Fatalf("%+v ran %v", res, ran)
	}
	// The state is read from disk again (a restart): automatic runs skip the folder.
	res, ran = run(e.req)
	if res.Outcome != engine.PartlyBlocked || strings.Join(ran, ",") != ",/Other" || res.Blocked[0].Reason != dupWhy {
		t.Fatalf("automatic: %+v ran %v", res, ran)
	}
	// A confirmation of deletes never forces a folder stopped for names.
	forced := e.req
	forced.ForceDeletes, forced.UserStarted = true, true
	if res, ran = run(forced); len(ran) != 3 || res.Outcome != engine.PartlyBlocked {
		t.Fatalf("forced: %+v ran %v", res, ran)
	}
	// Renamed: "Sync now" retries and the stop clears.
	dup = false
	user := e.req
	user.UserStarted = true
	if res, ran = run(user); res.Outcome != engine.OK || len(ran) != 3 || len(res.Blocked) != 0 {
		t.Fatalf("retry: %+v ran %v", res, ran)
	}
	if res, ran = run(e.req); res.Outcome != engine.OK || len(ran) != 3 {
		t.Fatalf("after: %+v ran %v", res, ran)
	}
}

// dupLink is an inner engine whose first link ends on a duplicate after it
// already moved a replaced file into the trash.
type dupLink struct{ fake }

func (f *dupLink) ApplyLink(_ context.Context, r engine.LinkRequest, _ engine.Preview) (engine.Result, error) {
	id, err := (&trash.Trash{Root: r.TrashRoot}).NewRun()
	if err != nil {
		return engine.Result{}, err
	}
	dir := filepath.Join(r.TrashRoot, id)
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("old"), 0o600); err != nil {
		return engine.Result{}, err
	}
	return engine.Result{Outcome: engine.DuplicateNames, Message: dupWhy, TrashDir: dir,
		Transfers: []engine.Transfer{{Op: engine.OpReplaced, Path: "old.txt"}}}, nil
}

func TestSwitchOnWithDuplicateStaysOffAndKeepsTheTrash(t *testing.T) {
	e := newEnv(t, "Dup")
	e.units(t, "", Unit{Folder: "Dup"})
	m := &Manager{Inner: &dupLink{}, Lister: noTwins{fakeLister{"Dup"}}}
	pr := engine.LinkRequest{Local: e.local, Dest: "remote:Pair", WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
	res, err := m.SwitchOnApply(context.Background(), pr, "Dup", "tok")
	var le *LinkError
	if !errors.As(err, &le) || !strings.Contains(err.Error(), dupWhy) {
		t.Fatalf("%v", err)
	}
	if st, _ := (Store{e.work}).Load(); st.Units[0].On || st.Units[0].Linked {
		t.Fatalf("recorded as on: %+v", st.Units[0])
	}
	if b, err := os.ReadFile(filepath.Join(res.TrashDir, "Dup", "old.txt")); err != nil || string(b) != "old" || filepath.Dir(res.TrashDir) != e.trash {
		t.Fatalf("trash not adopted: %q %v (%s)", b, err, res.TrashDir)
	}
	if len(res.Transfers) != 1 {
		t.Fatalf("transfers lost: %+v", res)
	}
}

// outcomes answers each unit by its folder ("" = root); "" is OK.
func outcomes(by map[string]engine.Outcome) *fake {
	return &fake{answer: func(r engine.Request) (engine.Result, error) {
		o := by[strings.TrimPrefix(strings.TrimPrefix(r.Dest, "remote:Pair"), "/")]
		res := engine.Result{Outcome: o}
		switch o {
		case engine.DuplicateNames:
			res.Message = dupWhy
		case engine.OK:
		default:
			res.Message = o.String()
		}
		return res, nil
	}}
}

// A same-name stop never takes over the outcome of a passing failure: the
// other folders keep their retry.
func TestDuplicateNamesBesideAFailingFolder(t *testing.T) {
	for _, failure := range []engine.Outcome{engine.Retryable, engine.LockHeld} {
		e := newEnv(t, "Bad", "Dup")
		e.units(t, "", on("Bad", ""), on("Dup", ""))
		by := map[string]engine.Outcome{"Bad": failure, "Dup": engine.DuplicateNames}
		run := func(only ...string) engine.Result {
			t.Helper()
			req := e.req
			req.Only = only
			res, err := daemonLike(outcomes(by), e.local).Sync(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			return res
		}
		// The first run meets both; later ones skip Dup and only list it.
		for _, only := range [][]string{nil, nil, {"Bad"}, {"", "Bad"}} {
			res := run(only...)
			if res.Outcome != failure || len(res.Blocked) != 0 {
				t.Fatalf("%v only %q: %+v", failure, only, res)
			}
			if !strings.Contains(res.Message, "folder Dup needs you: "+dupWhy) || !strings.Contains(res.Message, "folder Bad: "+failure.String()) {
				t.Fatalf("message %q", res.Message)
			}
		}
		by["Bad"] = engine.OK
		for _, only := range [][]string{nil, {"Bad"}} {
			res := run(only...)
			if res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 1 || res.Blocked[0].Folder != "Dup" || res.Message != "folder Dup needs you: "+dupWhy {
				t.Fatalf("after %v only %q: %+v", failure, only, res)
			}
		}
	}
}

// With no folder OK the pair shows what else is wrong; a delete-guard stop
// stays confirmable.
func TestDuplicateNamesRanksBelowOtherStops(t *testing.T) {
	for _, c := range []struct{ root, folder, want engine.Outcome }{
		{engine.DuplicateNames, engine.DeleteGuard, engine.DeleteGuard},
		{engine.DeleteGuard, engine.DuplicateNames, engine.DeleteGuard},
		{engine.DuplicateNames, engine.LockHeld, engine.LockHeld},
		{engine.DuplicateNames, engine.AccessCheckFailed, engine.AccessCheckFailed},
		{engine.DuplicateNames, engine.DuplicateNames, engine.DuplicateNames},
	} {
		e := newEnv(t, "A")
		e.units(t, "", on("A", ""))
		res, err := daemonLike(outcomes(map[string]engine.Outcome{"": c.root, "A": c.folder}), e.local).Sync(context.Background(), e.req)
		if err != nil || res.Outcome != c.want {
			t.Errorf("root %v, folder %v: %v %v, want %v", c.root, c.folder, res.Outcome, err, c.want)
		}
	}
}
