package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// SAFETY: uses the local-directory "cloud" of homeModeEnv, never a real remote.
func TestCloudListMarksAndReadOnly(t *testing.T) {
	e, cloud := homeModeEnv(t)
	os.WriteFile(filepath.Join(e.remote, "zeta.txt"), []byte("z"), 0o644)
	os.MkdirAll(filepath.Join(e.remote, "alpha"), 0o755)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}

	l, err := cl.CloudList("t", "")
	if err != nil || l.CloudFolder != "CF" || l.InsideCloudFolder || len(l.Entries) != 3 {
		t.Fatalf("root: %+v %v", l, err)
	}
	// folders first, then by name
	if l.Entries[0].Name != "alpha" || l.Entries[1].Name != "CF" || l.Entries[1].Sync != "cloud_folder" || l.Entries[2].Name != "zeta.txt" || l.Entries[2].Size != 1 {
		t.Errorf("order or marks: %+v", l.Entries)
	}
	l, err = cl.CloudList("t", "CF")
	if err != nil || !l.InsideCloudFolder {
		t.Fatalf("CF: %+v %v", l, err)
	}
	got := map[string]string{}
	for _, en := range l.Entries {
		got[en.Name] = en.Sync
	}
	if got["Documents"] != "off" || got["Trips"] != "off" {
		t.Errorf("top-level marks (nothing is on yet): %v", got)
	}
	if l, err = cl.CloudList("t", "CF/Trips"); err != nil || l.Entries[0].Sync != "" || !l.InsideCloudFolder {
		t.Errorf("below the cloud folder: %+v %v", l, err)
	}
	if _, err := cl.CloudList("t", "nothere"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("missing folder: %v", err)
	}
	if !exists(filepath.Join(cloud, "Trips", "t.txt")) || exists(filepath.Join(e.home, "Trips")) {
		t.Error("listing changed something")
	}
}
