package journal

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func openT(t *testing.T, path string, opts ...Option) *Journal {
	t.Helper()
	j, err := Open(path, opts...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return j
}

func w(path string) Entry { return Entry{Time: time.Now(), Op: OpWrite, Path: path} }

func mustAppend(t *testing.T, j *Journal, e Entry) uint64 {
	t.Helper()
	s, err := j.Append(e)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	return s
}

func newPath(t *testing.T) string { return filepath.Join(t.TempDir(), "state", "journal", "p.jsonl") }

func TestBasicsAndI6(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	if j.PendingCount() != 0 || j.Mark() != 0 || j.Damaged() {
		t.Fatal("new journal not empty")
	}
	a := mustAppend(t, j, w("a"))
	b := mustAppend(t, j, w("b"))
	if a != 1 || b != 2 || j.Mark() != 2 {
		t.Fatalf("seqs %d %d mark %d", a, b, j.Mark())
	}
	mark := j.Mark()
	c := mustAppend(t, j, Entry{Op: OpRename, Path: "n", OldPath: "o"}) // after Mark
	if err := j.Ack(mark); err != nil {
		t.Fatal(err)
	}
	pend := j.Pending()
	if len(pend) != 1 || pend[0].Seq != c || pend[0].OldPath != "o" {
		t.Fatalf("I6 violated: %+v", pend)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if st, _ := os.Stat(filepath.Dir(p)); st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", st.Mode())
	}
	pend[0].Path = "changed" // copy semantics
	if j.Pending()[0].Path != "n" {
		t.Fatal("Pending not a copy")
	}
	if _, err := j.Append(Entry{Op: "bogus", Path: "x"}); err == nil {
		t.Fatal("invalid op accepted")
	}
}

func TestAckRules(t *testing.T) {
	j := openT(t, newPath(t))
	defer j.Close()
	mustAppend(t, j, w("a"))
	mustAppend(t, j, w("b"))
	if err := j.Ack(3); !errors.Is(err, ErrAckBeyond) {
		t.Fatalf("want ErrAckBeyond, got %v", err)
	}
	if err := j.Ack(2); err != nil {
		t.Fatal(err)
	}
	if err := j.Ack(1); err != nil { // lower: no-op
		t.Fatal(err)
	}
	if err := j.Ack(0); err != nil {
		t.Fatal(err)
	}
	if j.PendingCount() != 0 {
		t.Fatal("pending after ack")
	}
	if s := mustAppend(t, j, w("c")); s != 3 {
		t.Fatalf("seq %d", s)
	}
}

func TestReopenSeqNeverReused(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	mustAppend(t, j, w("a"))
	mustAppend(t, j, w("b"))
	mustAppend(t, j, w("c"))
	if err := j.Ack(2); err != nil {
		t.Fatal(err)
	}
	j.Close()
	j = openT(t, p)
	if got := j.Pending(); len(got) != 1 || got[0].Seq != 3 || got[0].Path != "c" {
		t.Fatalf("pending %+v", got)
	}
	if err := j.Ack(3); err != nil {
		t.Fatal(err)
	}
	if err := j.Compact(); err != nil { // everything acked: file holds only base
		t.Fatal(err)
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != 0 || j.Mark() != 3 {
		t.Fatalf("pending %d mark %d", j.PendingCount(), j.Mark())
	}
	if s := mustAppend(t, j, w("d")); s != 4 {
		t.Fatalf("seq reused/skipped: %d", s)
	}
}

func goodJournal(t *testing.T, p string, n int) {
	t.Helper()
	j := openT(t, p)
	for i := 0; i < n; i++ {
		mustAppend(t, j, w(fmt.Sprintf("f%d", i)))
	}
	j.Close()
}

func TestTornTail(t *testing.T) {
	for name, tail := range map[string]string{
		"partial":    `1234abcd {"s":9,"t":"2026-01`,
		"bad crc":    "00000000 {\"s\":9,\"t\":\"2026-01-01T00:00:00Z\",\"o\":\"write\",\"p\":\"x\",\"op\":\"\",\"d\":false}\n",
		"garbage":    "\x00\x00\x00",
		"two garbag": "junk\njunk2",
	} {
		t.Run(name, func(t *testing.T) {
			p := newPath(t)
			goodJournal(t, p, 3)
			good, _ := os.ReadFile(p)
			f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString(tail)
			f.Close()
			j := openT(t, p)
			// Damage (not a torn tail) also records one overflow entry.
			wantDamaged := name == "two garbag" || name == "bad crc"
			wantPending, wantSeq := 3, uint64(4)
			if wantDamaged {
				wantPending, wantSeq = 4, 5
			}
			if j.PendingCount() != wantPending {
				t.Fatalf("pending %d", j.PendingCount())
			}
			if wantDamaged != (j.Pending()[wantPending-1].Op == OpOverflow) {
				t.Fatalf("overflow entry mismatch: %v", j.Pending())
			}
			if j.Damaged() != wantDamaged {
				t.Fatalf("damaged=%v", j.Damaged())
			}
			now, _ := os.ReadFile(p)
			if wantDamaged {
				// Rewritten by compaction: the good entries must survive.
				for i, e := range j.Pending()[:3] {
					if e.Seq != uint64(i+1) || e.Path != fmt.Sprintf("f%d", i) {
						t.Fatalf("good entry %d lost: %v", i, e)
					}
				}
			} else if !bytes.HasPrefix(now, good) || len(now) != len(good) {
				t.Fatal("tail not truncated")
			}
			if s := mustAppend(t, j, w("new")); s != wantSeq {
				t.Fatalf("seq %d", s)
			}
			j.Close()
			j = openT(t, p)
			defer j.Close()
			if j.PendingCount() != wantPending+1 || j.Damaged() {
				t.Fatalf("after reopen: %d damaged=%v", j.PendingCount(), j.Damaged())
			}
		})
	}
}

func TestMidFileCorruption(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 5)
	b, _ := os.ReadFile(p)
	lines := bytes.SplitAfter(b, []byte("\n"))
	lines[2][15] ^= 0x01 // inside the JSON of the third line
	os.WriteFile(p, bytes.Join(lines, nil), 0o600)
	j := openT(t, p)
	defer j.Close()
	if !j.Damaged() {
		t.Fatal("not damaged")
	}
	var seqs []uint64
	for _, e := range j.Pending() {
		seqs = append(seqs, e.Seq)
	}
	if fmt.Sprint(seqs) != "[1 2 4 5 6]" {
		t.Fatalf("seqs %v", seqs)
	}
	if s := mustAppend(t, j, w("x")); s != 7 {
		t.Fatalf("seq %d", s)
	}
}

func TestOutOfOrderIsDamage(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 3)
	b, _ := os.ReadFile(p)
	lines := bytes.SplitAfter(b, []byte("\n"))
	os.WriteFile(p, bytes.Join([][]byte{lines[0], lines[2], lines[1]}, nil), 0o600)
	j := openT(t, p)
	defer j.Close()
	if !j.Damaged() || j.PendingCount() != 4 { // valid entries are kept, plus the overflow
		t.Fatalf("damaged=%v pending=%d", j.Damaged(), j.PendingCount())
	}
}

func TestLongLine(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 2)
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(strings.Repeat("x", 3<<20) + "\n")
	f.Close()
	goodJournalAppend(t, p)
	j := openT(t, p)
	defer j.Close()
	if !j.Damaged() || j.PendingCount() != 4 { // 3 entries + overflow
		t.Fatalf("damaged=%v pending=%d", j.Damaged(), j.PendingCount())
	}
}

func goodJournalAppend(t *testing.T, p string) {
	t.Helper()
	// Append a valid record by hand-crafting it through a scratch journal.
	q := filepath.Join(t.TempDir(), "q.jsonl")
	j := openT(t, q)
	j.nextSeq = 3
	mustAppend(t, j, w("late"))
	j.Close()
	b, _ := os.ReadFile(q)
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.Write(b)
	f.Close()
}

// Truncate a copy at every byte offset: Open never fails and keeps every
// record that is complete before the cut.
func TestCrashTruncationEveryOffset(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	for i := 0; i < 5; i++ {
		mustAppend(t, j, w(fmt.Sprintf("f%d", i)))
	}
	if err := j.Ack(2); err != nil {
		t.Fatal(err)
	}
	mustAppend(t, j, w("last"))
	j.Close()
	full, _ := os.ReadFile(p)
	var ends []int
	for i, c := range full {
		if c == '\n' {
			ends = append(ends, i+1)
		}
	}
	for cut := 0; cut <= len(full); cut++ {
		cp := filepath.Join(t.TempDir(), "c.jsonl")
		os.WriteFile(cp, full[:cut], 0o600)
		c, err := Open(cp)
		if err != nil {
			t.Fatalf("cut %d: %v", cut, err)
		}
		complete := 0
		for _, e := range ends {
			if e <= cut {
				complete++
			}
		}
		// records: entries seq 1..5, ack(2), entry seq 6
		want := 0
		for r := 1; r <= complete; r++ {
			if r <= 5 && (complete < 6 || r > 2) {
				want++
			}
			if r == 7 {
				want++
			}
		}
		if c.PendingCount() != want || c.Damaged() {
			t.Fatalf("cut %d: pending %d want %d damaged %v", cut, c.PendingCount(), want, c.Damaged())
		}
		c.Close()
	}
}

// Copy the file right after each Append returns: every acknowledged entry is there.
func TestCrashCopyAfterEachAppend(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	for i := 1; i <= 20; i++ {
		mustAppend(t, j, w(fmt.Sprintf("f%d", i)))
		b, _ := os.ReadFile(p)
		cp := filepath.Join(t.TempDir(), "c.jsonl")
		os.WriteFile(cp, b, 0o600)
		c := openT(t, cp)
		if c.PendingCount() != i {
			t.Fatalf("after %d appends copy has %d", i, c.PendingCount())
		}
		c.Close()
	}
}

func readSeqsInFileOrder(t *testing.T, p string) []uint64 {
	t.Helper()
	b, _ := os.ReadFile(p)
	var out []uint64
	for _, l := range bytes.Split(b, []byte("\n")) {
		if len(l) == 0 {
			continue
		}
		r, ok := parseLine(l)
		if !ok {
			t.Fatalf("bad line %q", l)
		}
		if r.S != 0 {
			out = append(out, r.S)
		}
	}
	return out
}

func TestConcurrentAppend(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	const G, N = 16, 50
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[uint64]bool{}
	for g := 0; g < G; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < N; i++ {
				s, err := j.Append(w(fmt.Sprintf("g%d/%d", g, i)))
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if got[s] {
					t.Errorf("dup seq %d", s)
				}
				got[s] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	j.Close()
	seqs := readSeqsInFileOrder(t, p)
	if len(seqs) != G*N {
		t.Fatalf("file has %d", len(seqs))
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] <= seqs[i-1] {
			t.Fatalf("file order broken at %d", i)
		}
	}
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != G*N || j.Damaged() {
		t.Fatalf("reopen pending %d", j.PendingCount())
	}
}

func TestCompactionShrinksAndPreserves(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(2000))
	for i := 0; i < 100; i++ {
		s := mustAppend(t, j, w(fmt.Sprintf("file%d", i)))
		if i%2 == 1 {
			if err := j.Ack(s); err != nil { // keep acking: triggers compaction from Ack
				t.Fatal(err)
			}
		}
	}
	mustAppend(t, j, w("keep"))
	st, _ := os.Stat(p)
	if st.Size() > 6000 {
		t.Fatalf("file did not shrink: %d", st.Size())
	}
	want := j.Pending()
	j.Close()
	j = openT(t, p)
	defer j.Close()
	got := j.Pending()
	same := len(got) == len(want)
	for i := 0; same && i < len(got); i++ {
		same = got[i].Seq == want[i].Seq && got[i].Path == want[i].Path && got[i].Time.Equal(want[i].Time)
	}
	if !same || j.Damaged() {
		t.Fatal("pending changed by compaction")
	}
}

func TestCompactionCoalesces(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30))
	mustAppend(t, j, w("a"))                                       // 1 dropped
	mustAppend(t, j, w("b"))                                       // 2 kept
	mustAppend(t, j, w("a"))                                       // 3 kept
	mustAppend(t, j, Entry{Op: OpCreate, Path: "a"})               // 4 distinct op: kept
	mustAppend(t, j, Entry{Op: OpWrite, Path: "a", IsDir: true})   // 5 distinct dir flag: kept
	mustAppend(t, j, Entry{Op: OpOverflow})                        // 6 dropped
	mustAppend(t, j, Entry{Op: OpOverflow})                        // 7 kept
	mustAppend(t, j, Entry{Op: OpRename, Path: "n", OldPath: "o"}) // 8 kept
	mustAppend(t, j, Entry{Op: OpRename, Path: "n", OldPath: "p"}) // 9 kept
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	var seqs []uint64
	for _, e := range j.Pending() {
		seqs = append(seqs, e.Seq)
	}
	if fmt.Sprint(seqs) != "[2 3 4 5 7 8 9]" {
		t.Fatalf("seqs %v", seqs)
	}
	if s := mustAppend(t, j, w("z")); s != 10 {
		t.Fatalf("seq %d", s)
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != 8 || j.Mark() != 10 {
		t.Fatalf("reopen %d mark %d", j.PendingCount(), j.Mark())
	}
}

func TestCoalesceBoundsOfflineGrowth(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(4000))
	defer j.Close()
	for i := 0; i < 2000; i++ { // never acked
		mustAppend(t, j, w(fmt.Sprintf("same%d", i%3)))
	}
	st, _ := os.Stat(p)
	if st.Size() > 20000 {
		t.Fatalf("file grew to %d", st.Size())
	}
	pe := j.Pending()
	if len(pe) < 3 || pe[len(pe)-1].Seq != 2000 {
		t.Fatalf("highest seq lost: %+v", pe[len(pe)-1])
	}
}

func TestLeftoverTmpRemoved(t *testing.T) {
	p := newPath(t)
	goodJournal(t, p, 2)
	os.WriteFile(p+".tmp", []byte("half a compaction"), 0o600)
	j := openT(t, p)
	defer j.Close()
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp not removed")
	}
	if j.PendingCount() != 2 {
		t.Fatal("entries lost")
	}
}

func TestAppendsRaceCompaction(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(3000))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				mustAppend(t, j, w(fmt.Sprintf("g%d/%d", g, i)))
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			if err := j.Compact(); err != nil {
				t.Error(err)
			}
		}
	}()
	wg.Wait()
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != 800 || j.Damaged() {
		t.Fatalf("pending %d", j.PendingCount())
	}
	pe := j.Pending()
	for i := 1; i < len(pe); i++ {
		if pe[i].Seq <= pe[i-1].Seq {
			t.Fatal("order")
		}
	}
}

func TestSecondOpenFails(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	if _, err := Open(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("want ErrLocked, got %v", err)
	}
	// lock survives compaction
	mustAppend(t, j, w("a"))
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("after compaction: %v", err)
	}
	j.Close()
	j2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	j2.Close()
}

func TestCloseIdempotentAndCallsFail(t *testing.T) {
	j := openT(t, newPath(t))
	mustAppend(t, j, w("a"))
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Append(w("b")); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := j.Ack(1); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := j.Compact(); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestWriteFailure(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	mustAppend(t, j, w("a"))
	j.f.Close() // pull the fd out from under the writer
	if _, err := j.Append(w("b")); err == nil {
		t.Fatal("append succeeded on broken journal")
	}
	if _, err := j.Append(w("c")); err == nil {
		t.Fatal("later append succeeded")
	}
	if err := j.Ack(1); err == nil {
		t.Fatal("ack succeeded")
	}
	if err := j.Compact(); err == nil {
		t.Fatal("compact succeeded")
	}
	if j.Mark() != 1 || j.PendingCount() != 1 {
		t.Fatal("state changed by failed write")
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if s := mustAppend(t, j, w("d")); s != 2 { // seq 2 was consumed but never durable
		t.Fatalf("seq %d", s)
	}
}

func BenchmarkAppendParallel(b *testing.B) {
	j, err := Open(filepath.Join(b.TempDir(), "j.jsonl"), WithCompactSize(1<<30))
	if err != nil {
		b.Fatal(err)
	}
	defer j.Close()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := j.Append(Entry{Op: OpWrite, Path: "a/b"}); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
