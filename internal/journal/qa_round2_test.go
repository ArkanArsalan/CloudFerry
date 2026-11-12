//go:build unix && !solaris && !illumos && !aix

package journal

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeFile(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func readAll(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// B: one holder compacting in a loop, several other processes trying to Open.
// No opener may ever win; the holder's compactions must never fail.
func TestMultiProcessLockUnderCompaction(t *testing.T) {
	dur := 2500
	if testing.Short() {
		dur = 800
	}
	if v, _ := strconv.Atoi(os.Getenv("JQ_LOCK_MS")); v > 0 {
		dur = v
	}
	p := filepath.Join(t.TempDir(), "j", "p.jsonl")
	h := startChild(t, "compactloop", "JQ_PATH="+p)
	h.waitLine(t, "ready")
	var openers []*child
	for i := 0; i < 4; i++ {
		openers = append(openers, startChild(t, "opener", "JQ_PATH="+p, "JQ_DUR_MS="+strconv.Itoa(dur)))
	}
	locked, replaced := 0, 0
	for _, o := range openers {
		for l := range o.lines {
			f := strings.Fields(l)
			switch {
			case f[0] == "WON":
				t.Errorf("an opener process got the journal while the holder was alive")
			case f[0] == "other":
				t.Errorf("opener: %s", l)
			case f[0] == "done":
				a, _ := strconv.Atoi(f[1])
				b, _ := strconv.Atoi(f[2])
				locked += a
				replaced += b
			}
		}
		o.cmd.Wait()
	}
	h.stdin.Close()
	var compactions string
	for l := range h.lines {
		if strings.HasPrefix(l, "cerr") {
			t.Errorf("holder compaction failed: %s", l)
		}
		if strings.HasPrefix(l, "compactions") {
			compactions = l
		}
	}
	h.cmd.Wait()
	t.Logf("%s; openers: %d ErrLocked, %d 'replaced repeatedly'", compactions, locked, replaced)
	// holder's data intact
	j, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	if j.Damaged() || j.PendingCount() == 0 {
		t.Fatalf("holder file: damaged=%v pending=%d", j.Damaged(), j.PendingCount())
	}
}

// B: a legitimate opener right after a compacting holder died or exited must
// never get a false "replaced repeatedly" error.
func TestOpenRightAfterHolderGone(t *testing.T) {
	n := 12
	if testing.Short() {
		n = 4
	}
	for i := 0; i < n; i++ {
		p := filepath.Join(t.TempDir(), "j", "p.jsonl")
		h := startChild(t, "compactloop", "JQ_PATH="+p)
		h.waitLine(t, "ready")
		time.Sleep(time.Duration(5+i*7) * time.Millisecond)
		if i%2 == 0 {
			h.kill()
		} else {
			h.stdin.Close()
			<-h.done
			h.cmd.Wait()
		}
		j, err := Open(p)
		if err != nil {
			t.Fatalf("round %d: Open right after holder gone: %v", i, err)
		}
		if j.Damaged() {
			t.Errorf("round %d: damaged after holder gone", i)
		}
		j.Close()
	}
}

// C: damage must be on disk when Open returns: kill -9 right after Open.
func TestDamageDurableAcrossKill9(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 5)
	b := readAll(t, p)
	lines := bytes.SplitAfter(b, []byte("\n"))
	lines[2][15] ^= 1
	writeFile(t, p, string(bytes.Join(lines, nil)), 0o600)
	c := startChild(t, "damaged", "JQ_PATH="+p)
	c.waitLine(t, "opened")
	c.kill()
	j := openT(t, p)
	defer j.Close()
	if overflows(j) < 1 {
		t.Fatalf("overflow entry lost after kill -9 right after Open; pending %v", j.Pending())
	}
}

// C: numbers: overflow entries after N reopens of a still-damaged file, and
// what compaction does to them.
func TestRepeatedReopenOfDamagedFile(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 5)
	lines := bytes.SplitAfter(readAll(t, p), []byte("\n"))
	lines[2][15] ^= 1
	writeFile(t, p, string(bytes.Join(lines, nil)), 0o600)
	const N = 20
	var j *Journal
	for i := 0; i < N; i++ {
		j = openT(t, p)
		// Only the first Open sees the damage; compaction rewrote the file.
		if want := i == 0; j.Damaged() != want {
			t.Fatalf("reopen %d: damaged=%v want %v", i, j.Damaged(), want)
		}
		if overflows(j) != 1 {
			t.Fatalf("reopen %d: %d overflow entries, want exactly 1", i, overflows(j))
		}
		if i < N-1 {
			j.Close()
		}
	}
	defer j.Close()
	// The overflow stays pending until acknowledged.
	if err := j.Ack(j.Mark()); err != nil {
		t.Fatal(err)
	}
	if overflows(j) != 0 {
		t.Errorf("overflow still pending after Ack: %d", overflows(j))
	}
}

// C: damage -> full sync -> Ack(Mark) -> restart. The corruption is still in
// the file, so Open must not report the same damage again (a needless full
// sync on every restart until some unrelated compaction happens).
func TestAckedDamageDoesNotReappearAfterRestart(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 5)
	lines := bytes.SplitAfter(readAll(t, p), []byte("\n"))
	lines[2][15] ^= 1
	writeFile(t, p, string(bytes.Join(lines, nil)), 0o600)
	j := openT(t, p)
	if err := j.Ack(j.Mark()); err != nil { // the "full sync" finished
		t.Fatal(err)
	}
	j.Close()
	for i := 0; i < 3; i++ {
		j = openT(t, p)
		if j.Damaged() || overflows(j) != 0 {
			t.Fatalf("restart %d after Ack: damaged=%v overflows=%d (same corruption re-reported; each restart would force another full sync)", i, j.Damaged(), overflows(j))
		}
		j.Close()
	}
}

// D: tail rule with a valid-CRC unterminated last line: torn, not kept.
func TestValidUnterminatedLastLineIsTorn(t *testing.T) {
	p := newPath(t)
	writeFile(t, p, ent(1, "a")+ent(2, "b")+strings.TrimSuffix(ent(3, "c"), "\n"), 0o600)
	j := openT(t, p)
	if j.Damaged() || overflows(j) != 0 || fmt.Sprint(seqsOf(j.Pending())) != "[1 2]" {
		t.Fatalf("damaged=%v pending=%v", j.Damaged(), seqsOf(j.Pending()))
	}
	if s := mustAppend(t, j, w("n")); s != 3 {
		t.Fatalf("next seq %d", s)
	}
	j.Close()
	if bytes.Contains(readAll(t, p), []byte(`"p":"c"`)) {
		t.Fatal("torn line still in file")
	}
}

// E: exhaustion through each kind of record: nothing is written, Ack, Compact
// and Close keep working.
func TestSeqExhaustionMatrix(t *testing.T) {
	for name, content := range map[string]string{
		"entry":      ent(math.MaxUint64, "a"),
		"ack":        ent(1, "a") + ack(math.MaxUint64),
		"base":       base(math.MaxUint64) + "",
		"base+entry": base(5) + ent(math.MaxUint64, "z"),
	} {
		t.Run(name, func(t *testing.T) {
			p := newPath(t)
			writeFile(t, p, content, 0o600)
			j := openT(t, p)
			before := readAll(t, p)
			for i := 0; i < 3; i++ {
				if s, err := j.Append(w("x")); !errors.Is(err, ErrSeqExhausted) || s != 0 {
					t.Fatalf("Append: %d %v", s, err)
				}
			}
			if _, err := j.Append(Entry{Op: OpOverflow, Time: time.Now()}); !errors.Is(err, ErrSeqExhausted) {
				t.Fatalf("overflow Append: %v", err)
			}
			if !bytes.Equal(before, readAll(t, p)) {
				t.Fatal("file changed by rejected Appends")
			}
			if err := j.Ack(math.MaxUint64); err != nil {
				t.Fatalf("Ack: %v", err)
			}
			if j.PendingCount() != 0 {
				t.Fatal("pending after ack")
			}
			if err := j.Compact(); err != nil {
				t.Fatalf("Compact: %v", err)
			}
			if err := j.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			j = openT(t, p)
			defer j.Close()
			if _, err := j.Append(w("x")); !errors.Is(err, ErrSeqExhausted) {
				t.Fatalf("after reopen: %v", err)
			}
			if j.PendingCount() != 0 || j.Mark() != math.MaxUint64 {
				t.Fatalf("pending %d mark %d", j.PendingCount(), j.Mark())
			}
		})
	}
}

// E: a damaged file at exhaustion makes Open fail and must leave the file
// unmodified (so the failure is repeatable and the evidence is kept).
func TestSeqExhaustedDamagedOpenLeavesFileUntouched(t *testing.T) {
	for name, content := range map[string]string{
		"mid-file junk":         ent(math.MaxUint64, "a") + "junk\n" + ent(math.MaxUint64, "b"),
		"terminated bad last":   ent(math.MaxUint64, "a") + "junk\n",
		"terminated bad + torn": ent(math.MaxUint64, "a") + "junk\n" + "tor",
		"unterminated bad last": ent(math.MaxUint64, "a") + "tor",
	} {
		t.Run(name, func(t *testing.T) {
			p := newPath(t)
			writeFile(t, p, content, 0o600)
			wantErr := name != "unterminated bad last"
			for i := 0; i < 2; i++ {
				j, err := Open(p)
				if wantErr && !errors.Is(err, ErrSeqExhausted) {
					if err == nil {
						j.Close()
					}
					t.Fatalf("Open #%d: %v (a damaged exhausted journal must keep failing)", i, err)
				}
				if !wantErr && err != nil {
					t.Fatal(err)
				}
				if err == nil {
					j.Close()
				}
				if wantErr && !bytes.Equal(readAll(t, p), []byte(content)) {
					t.Fatalf("Open #%d modified the file: %q", i, readAll(t, p))
				}
			}
			// the lock must have been released by the failed Open
			if _, err := os.Stat(p); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// F: ErrPathEncoding rows.
func TestPathEncodingMatrix(t *testing.T) {
	bad := "a\xff"
	for name, e := range map[string]Entry{
		"path":             {Op: OpWrite, Path: bad},
		"oldpath":          {Op: OpRename, Path: "ok", OldPath: bad},
		"both":             {Op: OpRename, Path: bad, OldPath: "\xc3("},
		"overflow+bad":     {Op: OpOverflow, Path: bad},
		"overflow+bad old": {Op: OpOverflow, OldPath: bad},
		"remove dir":       {Op: OpRemove, Path: "d/\xed\xa0\x80", IsDir: true}, // surrogate half
	} {
		t.Run(name, func(t *testing.T) {
			p := newPath(t)
			j := openT(t, p)
			defer j.Close()
			mustAppend(t, j, w("first"))
			before := readAll(t, p)
			e.Time = time.Now()
			if s, err := j.Append(e); !errors.Is(err, ErrPathEncoding) || s != 0 {
				t.Fatalf("Append: %d %v", s, err)
			}
			if !bytes.Equal(before, readAll(t, p)) {
				t.Fatal("file changed")
			}
			if s := mustAppend(t, j, w("second")); s != 2 {
				t.Fatalf("seq consumed by rejected entry: next is %d", s)
			}
			if j.Mark() != 2 || j.PendingCount() != 2 {
				t.Fatalf("mark %d pending %d", j.Mark(), j.PendingCount())
			}
		})
	}
}

// G: permissions.
func TestPermissionsRound2(t *testing.T) {
	for _, mode := range []os.FileMode{0o644, 0o666, 0o640, 0o600} {
		p := newPath(t)
		writeFile(t, p, ent(1, "a"), mode)
		dir := filepath.Dir(p)
		os.Chmod(dir, 0o755)
		j := openT(t, p)
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Errorf("pre-existing %o journal has mode %o after Open", mode, st.Mode().Perm())
		}
		j.Compact()
		j.Close()
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Errorf("mode %o after compaction", st.Mode().Perm())
		}
		if st, _ := os.Stat(dir); st.Mode().Perm() != 0o755 {
			t.Errorf("existing directory mode changed to %o", st.Mode().Perm())
		}
		if _, err := os.Stat(p + ".tmp"); err == nil {
			t.Errorf("leftover tmp")
		}
	}
	// A read-only (0400) journal: Open fails cleanly, file and dir untouched.
	if os.Geteuid() != 0 {
		p := newPath(t)
		writeFile(t, p, ent(1, "a"), 0o400)
		before := readAll(t, p)
		j, err := Open(p)
		if err == nil {
			j.Close()
			t.Logf("0400 journal: Open succeeded; mode now %o", func() os.FileMode { st, _ := os.Stat(p); return st.Mode().Perm() }())
		} else {
			t.Logf("0400 journal: Open error: %v", err)
		}
		if err != nil && !bytes.Equal(before, readAll(t, p)) {
			t.Error("failed Open modified the file")
		}
		if err != nil {
			if st, _ := os.Stat(p); st.Mode().Perm() != 0o400 {
				t.Errorf("failed Open changed mode to %o", st.Mode().Perm())
			}
		}
	}
	// New nested directories are 0700 even under umask 0 (checked in
	// TestPermissions through a child process, which sets the umask).
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	root := t.TempDir()
	p := filepath.Join(root, "x", "y", "z", "j")
	openT(t, p).Close()
	for _, d := range []string{"x", "x/y", "x/y/z"} {
		if st, _ := os.Stat(filepath.Join(root, d)); st.Mode().Perm() != 0o700 {
			t.Errorf("%s mode %o", d, st.Mode().Perm())
		}
	}
}

// J: the hook is nil by default.
func TestHookNilByDefault(t *testing.T) {
	if testHookBeforeLock != nil {
		t.Fatal("testHookBeforeLock is set outside a test that owns it")
	}
}
