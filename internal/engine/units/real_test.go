package units

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// TestRealRcloneUnits runs the real rclone against two temp directories only
// (private empty config, scrubbed HOME/XDG, no remote names).
func TestRealRcloneUnits(t *testing.T) {
	bin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone not installed")
	}
	base := t.TempDir()
	for _, kv := range []string{"HOME=home", "XDG_CONFIG_HOME=xdg", "XDG_CACHE_HOME=cache", "XDG_DATA_HOME=data",
		"USERPROFILE=home", "APPDATA=appdata", "LOCALAPPDATA=localappdata"} {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, filepath.Join(base, v))
	}
	os.MkdirAll(filepath.Join(base, "home"), 0o700)
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "RCLONE_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	cfg := filepath.Join(base, "rc.conf")
	os.WriteFile(cfg, nil, 0o600)
	if out, err := exec.Command(bin, "--config", cfg, "listremotes").Output(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("SAFETY: listremotes must print nothing: %q %v", out, err)
	}
	local, remote := filepath.Join(base, "l"), filepath.Join(base, "r")
	write := func(p, c string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, side := range []string{local, remote} {
		for _, d := range []string{"", "Work"} {
			m := filepath.Join(side, d, rclonecmd.MarkerName)
			write(m, "m")
			os.Chtimes(m, mt, mt)
		}
		write(filepath.Join(side, "root.txt"), "r")
		write(filepath.Join(side, "Work", "keep.txt"), "k")
		write(filepath.Join(side, "Work", "old.txt"), "o")
	}
	e := newEnv(t)
	e.local, e.work, e.trash = local, filepath.Join(base, "w"), filepath.Join(base, "t")
	e.req = engine.Request{Local: local, Dest: remote, WorkDir: e.work, TrashRoot: e.trash,
		FiltersFile: e.filters, MaxDeletePercent: 50}
	if err := rclonecmd.WriteFilters(e.filters, []string{".cloudferry-*", "*.tmp"}); err != nil {
		t.Fatal(err)
	}
	e.units(t, "", on("Work", ""))
	r := &rclonecmd.Runner{RclonePath: bin, RcloneConfig: cfg, StopTimeout: 10 * time.Second}
	// First link of both units by hand, through the inner engine.
	pf, _ := os.ReadFile(e.filters)
	wf, _ := folderFilters(pf, "Work")
	for id, c := range map[string][]byte{RootID: rootFilters(pf), FolderID("Work"): wf} {
		writeIfChanged(unitFiltersPath(e.filters, id), c)
	}
	for _, u := range []struct{ folder, id string }{{"", RootID}, {"Work", FolderID("Work")}} {
		lr := engine.LinkRequest{Local: filepath.Join(local, u.folder), Dest: filepath.Join(remote, u.folder),
			WorkDir: unitWorkDir(e.work, u.id), TrashRoot: e.trash, FiltersFile: unitFiltersPath(e.filters, u.id)}
		pv, err := r.PreviewLink(context.Background(), lr)
		if err == nil {
			_, err = r.ApplyLink(context.Background(), lr, pv)
		}
		if err != nil {
			t.Fatalf("link %q: %v", u.folder, err)
		}
	}
	// Cloud side: delete Work/old.txt, change a root file and add a new Work file.
	os.Remove(filepath.Join(remote, "Work", "old.txt"))
	write(filepath.Join(remote, "root.txt"), "r2")
	write(filepath.Join(local, "Work", "new.txt"), "n")
	res, err := daemonLike(r, e.local).Sync(context.Background(), e.req)
	if err != nil || res.Outcome != engine.OK {
		t.Fatalf("sync: %v %+v", err, res)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "root.txt")); string(b) != "r2" {
		t.Fatal("root file not synced")
	}
	if _, err := os.Stat(filepath.Join(remote, "Work", "new.txt")); err != nil {
		t.Fatal("folder file not uploaded")
	}
	if _, err := os.Stat(filepath.Join(local, "Work", "old.txt")); err == nil {
		t.Fatal("cloud deletion not applied")
	}
	tr := trash.Trash{Root: e.trash}
	items, err := tr.List() // the overwritten root.txt is trashed too
	var old *trash.Item
	for i := range items {
		if items[i].Path == "Work/old.txt" {
			old = &items[i]
		}
	}
	if err != nil || old == nil || len(items) != 2 {
		t.Fatalf("trash %+v %v", items, err)
	}
	if _, err := tr.Restore(*old, local); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "Work", "old.txt")); string(b) != "o" {
		t.Fatal("restore did not land in Work/")
	}
}
