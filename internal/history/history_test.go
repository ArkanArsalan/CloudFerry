package history

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAddQueryPagePruneAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history.db")
	db, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-100 * 24 * time.Hour)
	var es []Entry
	for i := 0; i < 7; i++ {
		es = append(es, Entry{Time: now, Pair: "a", Kind: KindTransfer, Op: "upload", Path: fmt.Sprintf("dir/File%d.txt", i)})
	}
	es = append(es,
		Entry{Time: now, Pair: "b", Kind: KindError, Message: "Offline: no network"},
		Entry{Time: now, Pair: "a", Kind: KindSync, Message: "copied 7"},
		Entry{Time: old, Pair: "a", Kind: KindTransfer, Op: "delete-local", Path: "ancient.txt"})
	if err := db.Add(es...); err != nil {
		t.Fatal(err)
	}

	// Paging, newest first: 10 rows in pages of 4.
	var ids []int64
	before := int64(0)
	for page := 0; page < 10; page++ {
		got, next, err := db.Query(Filter{Before: before, Limit: 4})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range got {
			ids = append(ids, e.ID)
		}
		if next == 0 {
			break
		}
		before = next
	}
	if len(ids) != 10 {
		t.Fatalf("paging returned %d rows, want 10: %v", len(ids), ids)
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] >= ids[i-1] {
			t.Fatalf("not newest first: %v", ids)
		}
	}
	if got, _, _ := db.Query(Filter{Pair: "a", Kind: KindTransfer, Q: "FILE3"}); len(got) != 1 || got[0].Path != "dir/File3.txt" || got[0].Time.IsZero() {
		t.Errorf("pair+kind+q: %+v", got)
	}
	if got, _, _ := db.Query(Filter{Q: "no network"}); len(got) != 1 || got[0].Pair != "b" {
		t.Errorf("q on message: %+v", got)
	}
	if got, _, _ := db.Query(Filter{Pair: "b", Kind: KindTransfer}); len(got) != 0 {
		t.Errorf("filters must combine with AND: %+v", got)
	}

	n, err := db.Prune(now.Add(-90 * 24 * time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("Prune = %d, %v; want 1", n, err)
	}
	if got, _, _ := db.Query(Filter{Q: "ancient"}); len(got) != 0 {
		t.Errorf("pruned row still there: %+v", got)
	}
	db.Close()

	// A corrupt file is set aside and a fresh database works.
	if err := os.WriteFile(path, []byte(strings.Repeat("this is not a database ", 500)), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path, nil)
	if err != nil {
		t.Fatalf("Open on a corrupt file: %v", err)
	}
	defer db.Close()
	if err := db.Add(Entry{Pair: "a", Kind: KindSync}); err != nil {
		t.Fatal(err)
	}
	if got, _, err := db.Query(Filter{}); err != nil || len(got) != 1 {
		t.Fatalf("fresh db: %v %v", got, err)
	}
	if m, _ := filepath.Glob(path + ".corrupt-*"); len(m) != 1 {
		t.Errorf("corrupt file not set aside: %v", m)
	}
}

func TestHistoryFilesArePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	os.WriteFile(path, nil, 0o644) // an older, too open file
	db, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Add(Entry{Pair: "a", Kind: KindSync, Message: "x"}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return // no permission bits: the folder of the user's profile keeps others out
	}
	for _, ext := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(path + ext); err == nil && fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("history.db%s is %v", ext, fi.Mode().Perm())
		}
	}
}
