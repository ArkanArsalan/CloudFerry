package trash

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// otherDrive makes every rename fail as it does between two drives.
func otherDrive(t *testing.T) {
	t.Helper()
	rename = func(from, to string) error {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: errOtherDrive}
	}
	t.Cleanup(func() { rename = os.Rename })
}

func fileWith(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func contentOf(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func TestMoveAndRestoreAcrossDrives(t *testing.T) {
	base := t.TempDir()
	tr := Trash{Root: filepath.Join(base, "trash")}
	src := filepath.Join(base, "local", "d", "a.txt")
	fileWith(t, src, "content")
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	run, err := tr.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	otherDrive(t)
	if err := tr.Move(run, "d/a.txt", src); err != nil {
		t.Fatal(err)
	}
	trashed := filepath.Join(tr.Root, run, "d", "a.txt")
	if fi, err := os.Stat(trashed); err != nil || contentOf(trashed) != "content" || !fi.ModTime().Equal(old) {
		t.Fatalf("in the trash: %q %v", contentOf(trashed), err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("the source is still there: %v", err)
	}
	items, err := tr.List()
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	back, err := tr.Restore(items[0], filepath.Join(base, "local"))
	if err != nil || contentOf(back) != "content" {
		t.Fatalf("restored %q: %q %v", back, contentOf(back), err)
	}
	if _, err := os.Lstat(trashed); !os.IsNotExist(err) {
		t.Errorf("still in the trash: %v", err)
	}
}

// The original goes only when the copy is surely the same.
func TestMoveAcrossDrivesKeepsTheSourceUnlessTheCopyIsTheSame(t *testing.T) {
	for name, damage := range map[string]func(dst io.Writer, src io.Reader) (int64, error){
		"the copy is short": func(dst io.Writer, src io.Reader) (int64, error) {
			return io.CopyN(dst, src, 3)
		},
		"the copy has other bytes": func(dst io.Writer, src io.Reader) (int64, error) {
			n, err := io.WriteString(dst, "kontent")
			return int64(n), err
		},
		"the source grew meanwhile": func(dst io.Writer, src io.Reader) (int64, error) {
			n, err := io.Copy(dst, src)
			if err != nil {
				return n, err
			}
			f, err := os.OpenFile(src.(*os.File).Name(), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return n, err
			}
			defer f.Close()
			_, err = f.WriteString(" and a new line")
			return n, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			tr := Trash{Root: filepath.Join(base, "trash")}
			src := filepath.Join(base, "a.txt")
			fileWith(t, src, "content")
			run, err := tr.NewRun()
			if err != nil {
				t.Fatal(err)
			}
			otherDrive(t)
			copyContent = damage
			t.Cleanup(func() { copyContent = io.Copy })
			if err := tr.Move(run, "a.txt", src); err == nil {
				t.Error("the move succeeded")
			}
			if got := contentOf(src); got != "content" && got != "content and a new line" {
				t.Errorf("source: %q", got)
			}
			if _, err := os.Lstat(filepath.Join(tr.Root, run, "a.txt")); !os.IsNotExist(err) {
				t.Errorf("a bad copy was left in the trash: %v", err)
			}
		})
	}
}
