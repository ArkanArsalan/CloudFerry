package main

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/filestatus"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func TestSyncedFolders(t *testing.T) {
	root := t.TempDir()
	s := &setup{env: config.Env{Dirs: config.Dirs{State: filepath.Join(root, "state"), Data: filepath.Join(root, "data"), Runtime: filepath.Join(root, "run")}}}
	home, cloud := filepath.Join(root, "home"), filepath.Join(root, "cloud")
	in := func(n string) string { return filepath.Join(home, n) }
	put := func(name string, st pairState, us *units.State) {
		pp := s.paths(name)
		if err := writeState(pp.State, st); err != nil {
			t.Fatal(err)
		}
		if us != nil {
			if err := (units.Store{Dir: pp.WorkDir}).Save(*us); err != nil {
				t.Fatal(err)
			}
		}
	}
	unit := func(folder, at string, on bool) units.Unit {
		return units.Unit{Folder: folder, ID: units.FolderID(folder), Home: at, On: on}
	}
	homeState := func(root bool) *units.State {
		return &units.State{Mode: units.ModeUnits, HomeMode: true, Root: units.Unit{ID: units.RootID, On: root, Linked: root},
			Units: []units.Unit{unit("Documents", in("Documents"), true), unit("Music", in("Music"), false)}}
	}
	homePair := config.Pair{Name: "home", Local: home, HomeMode: true}
	plain := config.Pair{Name: "plain", Local: cloud}
	for _, c := range []struct {
		what  string
		pair  config.Pair
		state pairState
		units *units.State
		want  []platform.SyncedFolder
	}{
		{"not linked", plain, pairState{}, nil, nil},
		{"whole", plain, pairState{Linked: true}, nil, []platform.SyncedFolder{{Path: cloud}}},
		{"paused keeps them", plain, pairState{Linked: true, Paused: true}, nil, []platform.SyncedFolder{{Path: cloud}}},
		{"signed out", plain, pairState{Linked: true, SignedOut: true}, nil, nil},
		{"folder by folder", plain, pairState{Linked: true}, &units.State{Mode: units.ModeUnits, Units: []units.Unit{
			unit("a", "", true), unit("b", "", false), unit("Pictures", in("Pictures"), true), unit("Videos", in("Videos"), false)}},
			[]platform.SyncedFolder{{Path: cloud, Except: []string{filepath.Join(cloud, "b")}}, {Path: in("Pictures")}}},
		{"home mode", homePair, pairState{Linked: true}, homeState(false), []platform.SyncedFolder{{Path: in("Documents")}}},
		{"home mode with the home files", homePair, pairState{Linked: true}, homeState(true),
			[]platform.SyncedFolder{{Path: in("Documents")}, {Path: home, FilesOnly: true}}},
	} {
		put(c.pair.Name, c.state, c.units)
		got, err := syncedFolders(s, []config.Pair{c.pair})
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, %v; want %+v", c.what, got, err, c.want)
		}
	}
}

type fakeMenu struct {
	got  [][]platform.SyncedFolder
	fail error
}

func (f *fakeMenu) Sync(folders []platform.SyncedFolder) (bool, error) {
	f.got = append(f.got, folders)
	return true, f.fail
}

func TestMenuIsWrittenOnlyWhenTheFoldersChange(t *testing.T) {
	a, b := []platform.SyncedFolder{{Path: "/a"}}, []platform.SyncedFolder{{Path: "/b"}}
	now, readErr := a, error(nil)
	f := &fakeMenu{}
	m := &menuKeeper{menu: f, folders: func() ([]platform.SyncedFolder, error) { return now, readErr }, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	step := func(want int) {
		t.Helper()
		m.update()
		if len(f.got) != want {
			t.Errorf("written %d times, want %d", len(f.got), want)
		}
	}
	step(1) // at the start
	step(1)
	now = b
	step(2)
	readErr = errors.New("cannot read")
	now = nil
	step(2) // what cannot be read changes nothing
	readErr = nil
	step(3) // nothing is synced now: the entries go
	step(3)
	f.fail = errors.New("registry")
	now = a
	step(4)
	step(5) // tried again until it works
	f.fail = nil
	step(6)
	step(6)
}

// The app asks which pair a path of the right-click menu belongs to.
func TestFileStatusSaysWhichPair(t *testing.T) {
	root := t.TempDir()
	b := &daemonBackend{}
	for _, n := range []string{"a", "b"} {
		local := filepath.Join(root, n)
		b.ds = append(b.ds, &pairDaemon{pair: config.Pair{Name: n}, ft: filestatus.New(filestatus.Config{Roots: []string{local}})})
	}
	got := b.FileStatus([]string{filepath.Join(root, "b", "x"), filepath.Join(root, "a"), filepath.Join(root, "c")})
	want := []string{"b synced", "a synced", " outside"}
	for i, f := range got {
		if f.Pair+" "+f.State != want[i] {
			t.Errorf("%s: %q, want %q", f.Path, f.Pair+" "+f.State, want[i])
		}
	}
}
