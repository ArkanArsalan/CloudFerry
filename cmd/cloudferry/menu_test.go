package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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

func onePairKeeper(f *fakeMenu, read func(config.Pair) ([]platform.SyncedFolder, error), log io.Writer, names ...string) *menuKeeper {
	return &menuKeeper{menu: f, read: read, log: slog.New(slog.NewTextHandler(log, nil)), pairs: func() (out []config.Pair) {
		for _, n := range names {
			out = append(out, config.Pair{Name: n})
		}
		return out
	}}
}

func TestMenuIsWrittenOnlyWhenTheFoldersChange(t *testing.T) {
	a, b := []platform.SyncedFolder{{Path: "/a"}}, []platform.SyncedFolder{{Path: "/b"}}
	now := a
	f := &fakeMenu{}
	m := onePairKeeper(f, func(config.Pair) ([]platform.SyncedFolder, error) { return now, nil }, io.Discard, "p")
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
	now = nil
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

// One pair whose state cannot be read keeps its entries; the others are followed.
func TestMenuKeepsWhatItKnewOfAPairThatCannotBeRead(t *testing.T) {
	folders := map[string][]platform.SyncedFolder{"a": {{Path: "/a"}}, "b": {{Path: "/b"}}}
	broken := map[string]bool{}
	var log bytes.Buffer
	f := &fakeMenu{}
	m := onePairKeeper(f, func(p config.Pair) ([]platform.SyncedFolder, error) {
		if broken[p.Name] {
			return nil, errors.New("damaged file")
		}
		return folders[p.Name], nil
	}, &log, "a", "b")
	step := func(written int, want ...string) {
		t.Helper()
		m.update()
		var got []string
		for _, x := range f.got[len(f.got)-1] {
			got = append(got, x.Path)
		}
		if len(f.got) != written || !slices.Equal(got, want) {
			t.Errorf("written %d times, last %q; want %d, %q", len(f.got), got, written, want)
		}
	}
	step(1, "/a", "/b")
	broken["a"] = true
	folders["b"] = nil // signed out: its entries go although a cannot be read
	step(2, "/a")
	step(2, "/a")
	if n := strings.Count(log.String(), "damaged file"); n != 1 {
		t.Errorf("logged %d times:\n%s", n, log.String())
	}
	broken["a"] = false
	folders["a"] = []platform.SyncedFolder{{Path: "/a2"}}
	step(3, "/a2")
	broken["a"] = true // a new failure is logged again
	step(3, "/a2")
	if n := strings.Count(log.String(), "damaged file"); n != 2 {
		t.Errorf("logged %d times:\n%s", n, log.String())
	}
}

type menuSignal chan []platform.SyncedFolder

func (m menuSignal) Sync(folders []platform.SyncedFolder) (bool, error) {
	select {
	case m <- folders:
	default:
	}
	return true, nil
}

// The running daemon writes the menu for its linked pairs.
func TestDaemonWritesTheMenu(t *testing.T) {
	e := newTestEnv(t)
	e.needRclone(t)
	// The test folder is too long a place for the daemon's socket.
	run, err := os.MkdirTemp("", "cf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(run) })
	t.Setenv("XDG_RUNTIME_DIR", run)
	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeState((&setup{env: env}).paths("t").State, pairState{Linked: true}); err != nil {
		t.Fatal(err)
	}
	written := make(menuSignal, 1)
	old := folderMenu
	folderMenu = func() platform.FolderMenu { return written }
	t.Cleanup(func() { folderMenu = old })
	ctx, cancel := context.WithCancel(context.Background())
	var logs lockedBuf
	done := make(chan int, 1)
	go func() { done <- runDaemon(ctx, []string{"--config", e.cfg}, &logs, &logs) }()
	defer func() { cancel(); <-done }()
	select {
	case got := <-written:
		if len(got) != 1 || got[0].Path != e.local {
			t.Errorf("menu for %+v, want %s", got, e.local)
		}
	case <-time.After(time.Minute):
		t.Fatalf("no menu was written:\n%s", logs.String())
	}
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
