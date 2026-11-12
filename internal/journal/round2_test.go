//go:build unix && !solaris && !illumos && !aix

package journal

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A compaction lands between a second Open's os.OpenFile and its flock: the
// opened inode is now an orphan whose lock was just released. Open must notice,
// retry, and then see the holder's lock on the new file.
func TestOpenDetectsReplacedFile(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	mustAppend(t, j, w("a"))
	fired := 0
	testHookBeforeLock = func() {
		if fired == 0 {
			fired++
			if err := j.Compact(); err != nil {
				t.Errorf("Compact: %v", err)
			}
		}
	}
	defer func() { testHookBeforeLock = nil }()
	j2, err := Open(p)
	if err == nil {
		j2.Close()
		t.Fatal("second Open succeeded while the holder is open")
	}
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("want ErrLocked, got %v", err)
	}
	if fired != 1 {
		t.Fatalf("hook fired %d times", fired)
	}
	// The holder is unharmed: its compaction tmp file was not deleted, it
	// still writes to the live file.
	mustAppend(t, j, w("b"))
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != 2 {
		t.Fatalf("pending %d", j.PendingCount())
	}
}

// Holding a handle on the pre-compaction inode must not let a second Open in.
func TestOldInodeHandleNoSecondOpen(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	mustAppend(t, j, w("a"))
	old, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	if err := lockFile(old); err != nil { // lock on the orphan is free now
		t.Fatalf("orphan lock: %v", err)
	}
	for i := 0; i < 20; i++ {
		if j2, err := Open(p); err == nil {
			j2.Close()
			t.Fatal("second Open succeeded")
		} else if !errors.Is(err, ErrLocked) {
			t.Fatal(err)
		}
		if err := j.Compact(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSeqExhaustedAppend(t *testing.T) {
	for name, content := range map[string]string{
		"entry at max": ent(math.MaxUint64, "a"),
		"base at max":  base(math.MaxUint64),
	} {
		t.Run(name, func(t *testing.T) {
			p := newPath(t)
			os.MkdirAll(filepath.Dir(p), 0o700)
			os.WriteFile(p, []byte(content), 0o600)
			j := openT(t, p)
			defer j.Close()
			for i := 0; i < 2; i++ {
				if _, err := j.Append(w("b")); !errors.Is(err, ErrSeqExhausted) {
					t.Fatalf("Append: %v", err)
				}
			}
			if j.Mark() != math.MaxUint64 {
				t.Fatalf("Mark %d", j.Mark())
			}
			if err := j.Ack(math.MaxUint64); err != nil {
				t.Fatal(err)
			}
			if j.PendingCount() != 0 {
				t.Fatal("pending after ack")
			}
		})
	}
	// Reaching the limit through Append: the last seq works, the next does not.
	p := newPath(t)
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte(base(math.MaxUint64-1)), 0o600)
	j := openT(t, p)
	defer j.Close()
	if s := mustAppend(t, j, w("last")); s != math.MaxUint64 {
		t.Fatalf("seq %d", s)
	}
	if _, err := j.Append(w("x")); !errors.Is(err, ErrSeqExhausted) {
		t.Fatalf("Append: %v", err)
	}
	if j.PendingCount() != 1 {
		t.Fatal("pending")
	}
}

func TestSeqExhaustedWithDamageFailsOpen(t *testing.T) {
	p := newPath(t)
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte(ent(math.MaxUint64, "a")+"junk\n"+ent(math.MaxUint64, "b")), 0o600)
	if j, err := Open(p); !errors.Is(err, ErrSeqExhausted) {
		if err == nil {
			j.Close()
		}
		t.Fatalf("Open: %v", err)
	}
}

func overflows(j *Journal) int {
	n := 0
	for _, e := range j.Pending() {
		if e.Op == OpOverflow {
			n++
		}
	}
	return n
}

func TestDamageRecordedDurably(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 3)
	b, _ := os.ReadFile(p)
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("junk\n")
	f.Write(b[:len(b)/3]) // a stale copy of earlier lines: out-of-order seqs
	f.Close()
	j := openT(t, p)
	if !j.Damaged() || overflows(j) != 1 {
		t.Fatalf("damaged=%v overflows=%d", j.Damaged(), overflows(j))
	}
	if last := j.Pending()[j.PendingCount()-1]; last.Op != OpOverflow || last.Seq != j.Mark() {
		t.Fatalf("overflow is not the last durable entry: %+v mark %d", last, j.Mark())
	}
	// Compaction keeps it.
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	if overflows(j) != 1 {
		t.Fatal("overflow lost by compaction")
	}
	j.Close()
	j = openT(t, p)
	if overflows(j) != 1 || j.Damaged() {
		t.Fatalf("after reopen: overflows=%d damaged=%v", overflows(j), j.Damaged())
	}
	// Only an Ack covering it clears it.
	m := j.Mark()
	if err := j.Ack(m - 1); err != nil {
		t.Fatal(err)
	}
	if overflows(j) != 1 {
		t.Fatal("overflow cleared by a smaller Ack")
	}
	if err := j.Ack(m); err != nil {
		t.Fatal(err)
	}
	if overflows(j) != 0 {
		t.Fatal("overflow not cleared by covering Ack")
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if overflows(j) != 0 || j.PendingCount() != 0 {
		t.Fatal("overflow resurrected")
	}
}

func TestNoOverflowForCleanOrTornTail(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 3)
	j := openT(t, p)
	if j.Damaged() || overflows(j) != 0 {
		t.Fatal("clean file got an overflow")
	}
	j.Close()
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("deadbeef {\"s\":9,\"t\":") // unterminated tail
	f.Close()
	j = openT(t, p)
	defer j.Close()
	if j.Damaged() || overflows(j) != 0 || j.PendingCount() != 3 {
		t.Fatalf("torn tail: damaged=%v overflows=%d pending=%d", j.Damaged(), overflows(j), j.PendingCount())
	}
}

func TestTailRuleNewlineTerminated(t *testing.T) {
	for name, tc := range map[string]struct {
		tail    string
		damaged bool
	}{
		"unterminated bad": {"00000000 {}", false},
		"terminated bad":   {"00000000 {}\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPath(t)
			goodJournal(t, p, 2)
			f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString(tc.tail)
			f.Close()
			j := openT(t, p)
			defer j.Close()
			if j.Damaged() != tc.damaged || (overflows(j) == 1) != tc.damaged {
				t.Fatalf("damaged=%v overflows=%d", j.Damaged(), overflows(j))
			}
		})
	}
}

func TestPathEncodingRejected(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	for _, e := range []Entry{
		{Time: time.Now(), Op: OpWrite, Path: "a\xff"},
		{Time: time.Now(), Op: OpRename, Path: "ok", OldPath: "\xc3("},
	} {
		if _, err := j.Append(e); !errors.Is(err, ErrPathEncoding) {
			t.Fatalf("Append(%q): %v", e.Path, err)
		}
	}
	if s := mustAppend(t, j, w("fine")); s != 1 {
		t.Fatalf("a rejected entry consumed a seq: next is %d", s)
	}
}

func TestOpenCreatesAndReusesDirectory(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a", "b", "j.jsonl")
	for i := 0; i < 2; i++ { // fresh, then existing
		j := openT(t, p)
		mustAppend(t, j, w("x"))
		j.Close()
	}
	j := openT(t, p)
	defer j.Close()
	if j.PendingCount() != 2 {
		t.Fatalf("pending %d", j.PendingCount())
	}
	if _, err := os.Stat(filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
}
