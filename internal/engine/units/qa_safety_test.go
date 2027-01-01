package units

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func qaMgr(e *env, f *fake, cloud ...string) (*Manager, engine.LinkRequest) {
	pr := engine.LinkRequest{Local: e.local, Dest: "remote:Pair", WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
	return &Manager{Inner: f, Lister: fakeLister(cloud)}, pr
}

// The guard stays reported as blocked while another unit still tripped it.
func TestQASwitchOffKeepsGuardWhileAnotherUnitBlocked(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", "DeleteGuard"), on("B", "DeleteGuard"))
	m, pr := qaMgr(e, &fake{}, "A", "B")
	res, err := m.SwitchOff(pr, "A", false)
	if err != nil || res.GuardCleared {
		t.Fatalf("guard cleared although B is still blocked: %+v %v", res, err)
	}
	res, err = m.SwitchOff(pr, "B", false)
	if err != nil || !res.GuardCleared {
		t.Fatalf("guard should clear once no unit is blocked: %+v %v", res, err)
	}
}

// A symlink named like the folder is never moved into the trash.
func TestQASwitchOffRemoveLocalRefusesSymlink(t *testing.T) {
	e := newEnv(t)
	target := filepath.Join(e.base, "precious")
	os.MkdirAll(target, 0o755)
	os.WriteFile(filepath.Join(target, "x"), []byte("x"), 0o600)
	if err := os.Symlink(target, filepath.Join(e.local, "A")); err != nil {
		t.Skip(err)
	}
	e.units(t, "", on("A", ""))
	m, pr := qaMgr(e, &fake{}, "A")
	if _, err := m.SwitchOff(pr, "A", true); err == nil {
		t.Fatal("expected refusal")
	}
	if _, err := os.Lstat(filepath.Join(e.local, "A")); err != nil {
		t.Fatal("symlink moved")
	}
	if st, _ := (Store{e.work}).Load(); !st.Units[0].On {
		t.Fatal("state changed by a refused switch-off")
	}
}

// An unsafe folder name in "off" is refused before anything runs (no sync, no link).
func TestQAEnableRefusesPathyOffNameBeforeSync(t *testing.T) {
	e := newEnv(t, "A")
	f := &fake{}
	m, pr := qaMgr(e, f, "A")
	called := false
	_, err := m.EnableFolders(context.Background(), pr, []string{"../A"}, func(context.Context) error { called = true; return nil })
	if err == nil || called || len(f.reqs) != 0 {
		t.Fatalf("err %v syncWhole called %v", err, called)
	}
	if st, _ := (Store{e.work}).Load(); st.Mode != ModeWhole {
		t.Fatal("mode changed")
	}
}

// A failing whole-pair sync refuses the migration with no state written.
func TestQAEnableRefusedWhenWholeSyncFails(t *testing.T) {
	e := newEnv(t, "A")
	m, pr := qaMgr(e, &fake{}, "A")
	_, err := m.EnableFolders(context.Background(), pr, nil, func(context.Context) error { return os.ErrInvalid })
	if err == nil {
		t.Fatal("expected error")
	}
	if _, serr := os.Stat(filepath.Join(e.work, "units")); serr == nil {
		t.Fatal("units dir created although the whole sync failed")
	}
}

// Switching a guard-blocked folder off and on forgets the old outcome: a later
// forced run must not force it.
func TestQASwitchOnClearsStaleGuardOutcome(t *testing.T) {
	e := newEnv(t, "A")
	e.units(t, "", on("A", "DeleteGuard"))
	f := &fake{}
	m, pr := qaMgr(e, f, "A")
	if _, err := m.SwitchOff(pr, "A", false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SwitchOnApply(context.Background(), pr, "A", "tok"); err != nil {
		t.Fatal(err)
	}
	e.req.ForceDeletes = true
	if _, err := daemonLike(f, e.local).Sync(context.Background(), e.req); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.reqs {
		if r.ForceDeletes {
			t.Fatalf("force reached %s", r.Local)
		}
	}
}
