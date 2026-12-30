package journal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func pendSet(j *Journal) map[uint64]Entry {
	m := map[uint64]Entry{}
	for _, e := range j.Pending() {
		m[e.Seq] = e
	}
	return m
}

// I6 under concurrency: Ack(mark) never clears an entry with seq > mark, and
// an Append that was *called* after Mark returned always has seq > mark.
func TestI6Concurrent(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30))
	var (
		mu       sync.Mutex
		returned []uint64
		lastMark atomic.Uint64
		stop     atomic.Bool
		wg       sync.WaitGroup
		lateLow  atomic.Int64 // returned after Mark() returned but seq <= mark
		calledOK atomic.Int64
	)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; !stop.Load(); i++ {
				m0 := lastMark.Load() // a mark that had already been returned
				s, err := j.Append(w(fmt.Sprintf("g%d/%d", g, i)))
				if err != nil {
					t.Error(err)
					return
				}
				if s <= m0 {
					t.Errorf("Append called after Mark()=%d returned got seq %d", m0, s)
				}
				calledOK.Add(1)
				mu.Lock()
				returned = append(returned, s)
				mu.Unlock()
			}
		}(g)
	}
	var lastAck uint64
	for i := 0; i < 300; i++ {
		m := j.Mark()
		lastMark.Store(m)
		time.Sleep(time.Duration(rand.Intn(300)) * time.Microsecond)
		mu.Lock()
		snap := append([]uint64(nil), returned...)
		mu.Unlock()
		if err := j.Ack(m); err != nil {
			t.Fatal(err)
		}
		lastAck = max(lastAck, m)
		have := pendSet(j)
		for _, s := range snap {
			if s > m {
				if _, ok := have[s]; !ok {
					t.Fatalf("I6: seq %d (> mark %d) cleared by Ack(%d)", s, m, m)
				}
			}
		}
		for s := range have {
			if s <= lastAck {
				t.Fatalf("seq %d <= acked %d still pending", s, lastAck)
			}
		}
	}
	stop.Store(true)
	wg.Wait()
	_ = lateLow.Load()
	j.Close()
	j2 := openT(t, p)
	defer j2.Close()
	have := pendSet(j2)
	for _, s := range returned {
		if s > lastAck {
			if _, ok := have[s]; !ok {
				t.Fatalf("seq %d > ack %d lost after reopen", s, lastAck)
			}
		}
	}
	t.Logf("%d appends, last ack %d", calledOK.Load(), lastAck)
}

// Documents what Mark returns while appends are in flight: the highest
// durable seq, never a seq whose line is not yet on disk, and with no gaps.
func TestMarkSemanticsInFlight(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30))
	defer j.Close()
	var stop atomic.Bool
	var wg sync.WaitGroup
	var returnedMax atomic.Uint64
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; !stop.Load(); i++ {
				s, err := j.Append(w(fmt.Sprintf("g%d/%d", g, i)))
				if err != nil {
					t.Error(err)
					return
				}
				for {
					o := returnedMax.Load()
					if s <= o || returnedMax.CompareAndSwap(o, s) {
						break
					}
				}
			}
		}(g)
	}
	aheadOfReturn := 0
	for i := 0; i < 1000; i++ {
		rm := returnedMax.Load()
		m := j.Mark()
		if m < rm {
			t.Fatalf("Mark %d below a seq (%d) whose Append already returned", m, rm)
		}
		if m > rm {
			aheadOfReturn++
		}
		if m != 0 && !inFile(t, p, 256<<10, m) {
			t.Fatalf("Mark %d visible but not in the file", m)
		}
	}
	stop.Store(true)
	wg.Wait()
	pe := j.Pending()
	for i, e := range pe {
		if e.Seq != uint64(i+1) {
			t.Fatalf("gap in seqs at %d: %d", i, e.Seq)
		}
	}
	t.Logf("Mark was ahead of the highest seq already returned to a caller in %d/1000 samples (durable but Append not yet returned)", aheadOfReturn)
}

// Nothing is visible in Pending/Mark before its line is in the file; an Ack is
// visible only after its record is in the file.
func TestVisibilityImpliesOnDisk(t *testing.T) {
	p := newPath(t)
	// No compaction by either trigger: it may drop an acked line between the
	// observation and the read, so the file must only grow here.
	j := openT(t, p, WithCompactSize(1<<62), WithCompactDead(1<<30))
	defer j.Close()
	var stop atomic.Bool
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			// Bounded, so that a slow machine cannot grow the file without limit.
			for i := 0; i < 20000 && !stop.Load(); i++ {
				if _, err := j.Append(w(fmt.Sprintf("g%d/%d", g, i))); err != nil {
					t.Error(err)
					return
				}
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if m := j.Mark(); m > 0 {
				if err := j.Ack(m); err != nil {
					t.Error(err)
					return
				}
			}
			time.Sleep(200 * time.Microsecond)
		}
	}()
	file, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	onDisk := map[uint64]bool{}
	var rest []byte // an incomplete last line, finished by a later read
	// Keep looking while the writers make progress, not for a fixed count only.
	for i := 0; i < 1500 || j.Mark() < 20000; i++ {
		pe := j.Pending() // observe memory first, then disk
		cnt := j.PendingCount()
		more, err := io.ReadAll(file) // only what was added since the last read
		if err != nil {
			t.Fatal(err)
		}
		lines := bytes.Split(append(rest, more...), []byte("\n"))
		rest = lines[len(lines)-1]
		for _, l := range lines[:len(lines)-1] {
			if _, after, ok := bytes.Cut(l, []byte(`{"s":`)); ok {
				num, _, _ := bytes.Cut(after, []byte(","))
				if seq, err := strconv.ParseUint(string(num), 10, 64); err == nil {
					onDisk[seq] = true
				}
			}
		}
		for _, e := range pe {
			if !onDisk[e.Seq] {
				t.Fatalf("pending seq %d not in file", e.Seq)
			}
		}
		_ = cnt
	}
	stop.Store(true)
	wg.Wait()
	j.Close()
	j2 := openT(t, p)
	defer j2.Close()
	if j2.Damaged() {
		t.Fatal("damaged")
	}
}

func hasSeq(data []byte, seq uint64) bool {
	return bytes.Contains(data, []byte(fmt.Sprintf(`{"s":%d,`, seq)))
}

// inFile looks in the last n bytes first, then in the whole file: on a slow
// machine newer lines can push the wanted one out of the tail.
func inFile(t *testing.T, p string, n int64, seq uint64) bool {
	t.Helper()
	return hasSeq(tailOf(t, p, n), seq) || hasSeq(tailOf(t, p, 1<<62), seq)
}

func tailOf(t *testing.T, p string, n int64) []byte {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	off := max(0, st.Size()-n)
	b := make([]byte, st.Size()-off)
	f.ReadAt(b, off)
	return b
}

func TestAckVisibleOnlyAfterDurable(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30))
	defer j.Close()
	for i := 0; i < 50; i++ {
		mustAppend(t, j, w(fmt.Sprintf("f%d", i)))
	}
	var done atomic.Bool
	go func() {
		defer done.Store(true)
		if err := j.Ack(50); err != nil {
			t.Error(err)
		}
	}()
	for !done.Load() {
		if j.PendingCount() < 50 { // ack became visible in memory
			data, _ := os.ReadFile(p)
			if !bytes.Contains(data, []byte(`{"ack":50}`)) {
				t.Fatal("ack visible in memory before its record is in the file")
			}
			break
		}
		runtime.Gosched()
	}
}

func TestFailureReadOnlyDirBeforeCompaction(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30))
	defer j.Close()
	for i := 0; i < 5; i++ {
		mustAppend(t, j, w(fmt.Sprintf("f%d", i)))
	}
	unblock := blockCompaction(t, p)
	defer unblock()
	err := j.Compact()
	if err == nil {
		t.Fatal("Compact succeeded although it was blocked")
	}
	t.Logf("Compact error: %v", err)
	if j.PendingCount() != 5 {
		t.Fatalf("pending changed to %d", j.PendingCount())
	}
	// a failed compaction must not be fatal for the journal: file is still writable
	s, aerr := j.Append(w("after"))
	t.Logf("Append after failed compaction: seq=%d err=%v", s, aerr)
	if aerr != nil {
		t.Errorf("a failed compaction poisoned the journal: %v", aerr)
	}
	if _, e := os.Stat(p + ".tmp"); e == nil {
		t.Error("tmp left behind")
	}
	unblock()
	if err := j.Compact(); err != nil {
		t.Fatalf("Compact after dir restored: %v", err)
	}
	j.Close()
	j2 := openT(t, p)
	defer j2.Close()
	if j2.PendingCount() != 6 {
		t.Fatalf("pending after reopen %d", j2.PendingCount())
	}
}

// Auto-compaction failing (read-only dir) must not wedge appends or retry on
// every batch.
func TestAutoCompactFailureDoesNotBreakAppend(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root")
	}
	p := newPath(t)
	j := openT(t, p, WithCompactSize(500))
	defer j.Close()
	mustAppend(t, j, w("a"))
	unblock := blockCompaction(t, p)
	defer unblock()
	for i := 0; i < 50; i++ {
		if _, err := j.Append(w(fmt.Sprintf("f%d", i))); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	unblock()
	j.Close()
	j2 := openT(t, p)
	defer j2.Close()
	if j2.PendingCount() != 51 {
		t.Fatalf("pending %d", j2.PendingCount())
	}
}

// The journal file is unlinked while open. Records the behaviour. Windows does
// not let an open file be removed, which the test then checks.
func TestFileRemovedUnderOpenJournal(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	mustAppend(t, j, w("a"))
	err := os.Remove(p)
	if runtime.GOOS == "windows" {
		if err == nil {
			t.Error("the journal was removed while it was open")
		}
	} else if err != nil {
		t.Fatal(err)
	}
	s, err := j.Append(w("b"))
	t.Logf("Append after unlink: seq=%d err=%v", s, err)
	if err := j.Compact(); err != nil {
		t.Logf("Compact after unlink: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Logf("Close: %v", err)
	}
	j2, err := Open(p)
	if err != nil {
		t.Fatalf("reopen after unlink: %v", err)
	}
	defer j2.Close()
	t.Logf("after unlink+compact+reopen: pending=%d", j2.PendingCount())
}

func TestFailedFDConsistencyAndClose(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	mustAppend(t, j, w("a"))
	j.f.Close()
	var wg sync.WaitGroup
	var errs, oks atomic.Int64
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if _, err := j.Append(w(fmt.Sprintf("x%d/%d", g, i))); err != nil {
					errs.Add(1)
				} else {
					oks.Add(1)
				}
			}
		}(g)
	}
	wg.Wait()
	if oks.Load() != 0 {
		t.Fatalf("%d appends succeeded on a closed fd", oks.Load())
	}
	if j.PendingCount() != 1 || j.Mark() != 1 {
		t.Fatalf("memory changed: pending %d mark %d", j.PendingCount(), j.Mark())
	}
	done := make(chan struct{})
	go func() { j.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung after failure")
	}
	if _, err := j.Append(w("z")); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
}

func TestCompactionPropertyRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 30; round++ {
		p := newPath(t)
		j := openT(t, p, WithCompactSize(1<<30))
		type key struct {
			op   Op
			p, o string
			d    bool
		}
		model := map[uint64]Entry{}
		var all []Entry
		var ackd uint64
		for i := 0; i < 200; i++ {
			e := Entry{Time: time.Unix(int64(i), 0).UTC(), Op: []Op{OpCreate, OpWrite, OpRemove, OpRename}[rng.Intn(4)], Path: fmt.Sprintf("p%d", rng.Intn(4)), IsDir: rng.Intn(5) == 0}
			if e.Op == OpRename {
				e.OldPath = fmt.Sprintf("o%d", rng.Intn(3))
			}
			e.Seq = mustAppend(t, j, e)
			model[e.Seq] = e
			all = append(all, e)
			switch rng.Intn(12) {
			case 0:
				if err := j.Compact(); err != nil {
					t.Fatal(err)
				}
			case 1:
				if m := j.Mark(); m > ackd {
					ackd = m - uint64(rng.Intn(int(m-ackd)))
					if err := j.Ack(ackd); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		if err := j.Compact(); err != nil {
			t.Fatal(err)
		}
		// expected: highest-seq per key among seq > ackd
		hi := map[key]uint64{}
		for _, e := range all {
			if e.Seq > ackd {
				k := key{e.Op, e.Path, e.OldPath, e.IsDir}
				hi[k] = max(hi[k], e.Seq)
			}
		}
		got := j.Pending()
		if !sort.SliceIsSorted(got, func(a, b int) bool { return got[a].Seq < got[b].Seq }) {
			t.Fatal("pending not sorted")
		}
		if len(got) != len(hi) {
			t.Fatalf("round %d: %d pending, want %d distinct", round, len(got), len(hi))
		}
		for _, e := range got {
			k := key{e.Op, e.Path, e.OldPath, e.IsDir}
			if hi[k] != e.Seq {
				t.Fatalf("round %d: key %v has seq %d, want highest %d", round, k, e.Seq, hi[k])
			}
			if o := model[e.Seq]; o.Path != e.Path || !o.Time.Equal(e.Time) {
				t.Fatalf("seq %d content changed", e.Seq)
			}
		}
		next := mustAppend(t, j, w("zz"))
		if next != uint64(len(all))+1 {
			t.Fatalf("seq did not continue: %d", next)
		}
		j.Close()
		j2 := openT(t, p)
		if j2.PendingCount() != len(hi)+1 || j2.Damaged() {
			t.Fatalf("reopen mismatch")
		}
		j2.Close()
	}
}

func TestCompactCreateRemoveCreate(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	mustAppend(t, j, Entry{Op: OpCreate, Path: "f"})
	mustAppend(t, j, Entry{Op: OpRemove, Path: "f"})
	mustAppend(t, j, Entry{Op: OpCreate, Path: "f"})
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	got := j.Pending()
	// create@1 is dropped (superseded by create@3), remove@2 must survive and keep its order relative to create@3
	if len(got) != 2 || got[0].Op != OpRemove || got[0].Seq != 2 || got[1].Op != OpCreate || got[1].Seq != 3 {
		t.Fatalf("got %+v", got)
	}
	j.Close()
}

func TestZeroPendingCompaction(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	for i := 0; i < 10; i++ {
		mustAppend(t, j, w(fmt.Sprintf("f%d", i)))
	}
	if err := j.Ack(10); err != nil {
		t.Fatal(err)
	}
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	if n := bytes.Count(data, []byte("\n")); n != 1 || !bytes.Contains(data, []byte(`{"base":10}`)) {
		t.Fatalf("file after zero-pending compaction: %q", data)
	}
	if s := mustAppend(t, j, w("n")); s != 11 {
		t.Fatalf("seq %d", s)
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if s := mustAppend(t, j, w("m")); s != 12 || j.PendingCount() != 2 {
		t.Fatalf("seq %d pending %d", s, j.PendingCount())
	}
}

func TestCompactRacingCloseAndAfterClose(t *testing.T) {
	for i := 0; i < 200; i++ {
		p := newPath(t)
		j := openT(t, p)
		mustAppend(t, j, w("a"))
		var wg sync.WaitGroup
		var cerr error
		wg.Add(2)
		go func() { defer wg.Done(); cerr = j.Compact() }()
		go func() { defer wg.Done(); j.Close() }()
		wg.Wait()
		if cerr != nil && !errors.Is(cerr, ErrClosed) {
			t.Fatalf("iter %d: Compact: %v", i, cerr)
		}
		if err := j.Compact(); !errors.Is(err, ErrClosed) {
			t.Fatalf("Compact after Close: %v", err)
		}
		j2 := openT(t, p)
		if j2.PendingCount() != 1 || j2.Damaged() {
			t.Fatalf("iter %d: pending %d damaged %v", i, j2.PendingCount(), j2.Damaged())
		}
		j2.Close()
	}
}

// Dead-record trigger (not size) bounds the file.
func TestCompactionDeadTrigger(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30), WithCompactDead(40))
	defer j.Close()
	for i := 0; i < 300; i++ {
		s := mustAppend(t, j, w(fmt.Sprintf("file%d", i)))
		if err := j.Ack(s); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := os.Stat(p)
	if st.Size() > 40*400 {
		t.Fatalf("dead-record trigger did not bound the file: %d bytes", st.Size())
	}
}

// Long run with steady churn: file size stays bounded (criterion e).
func TestJournalBoundedUnderChurn(t *testing.T) {
	n := 4000
	if testing.Short() {
		n = 800
	}
	p := newPath(t)
	j := openT(t, p, WithCompactSize(8<<10), WithCompactDead(200))
	defer j.Close()
	var maxSize int64
	for i := 0; i < n; i++ {
		s := mustAppend(t, j, w(fmt.Sprintf("dir/file%d", i%50)))
		if i%10 == 9 {
			if err := j.Ack(s); err != nil {
				t.Fatal(err)
			}
		}
		if i%50 == 0 {
			st, _ := os.Stat(p)
			maxSize = max(maxSize, st.Size())
		}
	}
	if maxSize > 64<<10 {
		t.Fatalf("file grew to %d bytes", maxSize)
	}
	t.Logf("max size %d after %d appends", maxSize, n)
}

// A second Open racing a compaction must never get the lock.
func TestLockHeldAcrossCompactionRace(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	mustAppend(t, j, w("a"))
	var stop atomic.Bool
	var got atomic.Int64
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				j2, err := Open(p)
				if err == nil {
					got.Add(1)
					j2.Close()
				} else if !errors.Is(err, ErrLocked) {
					t.Errorf("Open: %v", err)
					return
				}
			}
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := j.Compact(); err != nil {
			t.Errorf("Compact failed (a competing Open that won the lock deletes the compaction tmp file): %v", err)
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	if got.Load() > 0 {
		t.Fatalf("second Open succeeded %d times while the first still held the journal (lock lost around compaction rename)", got.Load())
	}
}

func TestCloseWithInflightAppends(t *testing.T) {
	for it := 0; it < 40; it++ {
		p := newPath(t)
		j := openT(t, p)
		var mu sync.Mutex
		var okSeqs []uint64
		var wg sync.WaitGroup
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := 0; ; i++ {
					s, err := j.Append(w(fmt.Sprintf("g%d/%d", g, i)))
					if err != nil {
						if !errors.Is(err, ErrClosed) {
							t.Errorf("unexpected error %v", err)
						}
						return
					}
					mu.Lock()
					okSeqs = append(okSeqs, s)
					mu.Unlock()
				}
			}(g)
		}
		time.Sleep(time.Duration(rand.Intn(5000)) * time.Microsecond)
		var cw sync.WaitGroup
		for c := 0; c < 3; c++ { // concurrent double Close
			cw.Add(1)
			go func() { defer cw.Done(); j.Close() }()
		}
		cw.Wait()
		wg.Wait()
		j2 := openT(t, p)
		have := pendSet(j2)
		for _, s := range okSeqs {
			if _, ok := have[s]; !ok {
				t.Fatalf("iter %d: seq %d returned to caller but missing after reopen", it, s)
			}
		}
		if len(have) < len(okSeqs) {
			t.Fatal("count")
		}
		j2.Close()
	}
}

func TestNoGoroutineLeak(t *testing.T) {
	runtime.GC()
	before := runtime.NumGoroutine()
	p := newPath(t)
	for i := 0; i < 300; i++ {
		j := openT(t, p)
		mustAppend(t, j, w("a"))
		j.Close()
	}
	// failed opens too
	j := openT(t, p)
	for i := 0; i < 100; i++ {
		if _, err := Open(p); err == nil {
			t.Fatal("expected lock error")
		}
	}
	j.Close()
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines %d -> %d", before, after)
	}
}

func TestEntryContentRoundTrip(t *testing.T) {
	paths := map[string]string{
		"spaces":    "a b/ c  d .txt",
		"unicode":   "日本語/файл/é/😀.txt",
		"newline":   "line1\nline2",
		"quote":     `say "hi"`,
		"backslash": `a\b\\c`,
		"jsonish":   `{"s":1,"o":"write"}`,
		"html":      "<a>&b</a>",
		"nul":       "a\x00b",
		"tab":       "a\tb",
		"u2028":     "a b",
		"64KiB":     strings.Repeat("d/", 32<<10),
	}
	p := newPath(t)
	j := openT(t, p)
	want := map[uint64]string{}
	for name, pa := range paths {
		s, err := j.Append(Entry{Time: time.Now(), Op: OpRename, Path: pa, OldPath: pa + "-old", IsDir: len(name)%2 == 0})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want[s] = pa
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.Damaged() {
		t.Fatal("damaged")
	}
	for _, e := range j.Pending() {
		if e.Path != want[e.Seq] || e.OldPath != want[e.Seq]+"-old" {
			t.Errorf("seq %d path round trip changed: %q", e.Seq, e.Path[:min(40, len(e.Path))])
		}
	}
	if len(j.Pending()) != len(paths) {
		t.Fatal("count")
	}
}

// Linux file names are arbitrary bytes. The consumer must see the same path
// before and after a restart, and it must be the real path.
func TestInvalidUTF8PathRoundTrip(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	bad := "caf\xe9/\xff\xfe.txt"
	_, err := j.Append(Entry{Time: time.Now(), Op: OpWrite, Path: bad})
	if !errors.Is(err, ErrPathEncoding) {
		t.Fatalf("invalid-UTF-8 path must be rejected with ErrPathEncoding, got %v", err)
	}
	if j.PendingCount() != 0 {
		t.Fatal("rejected entry was recorded")
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != 0 || j.Mark() != 0 {
		t.Fatalf("rejected entry left traces: pending %d mark %d", j.PendingCount(), j.Mark())
	}
}

func TestTimeRoundTripAndLimits(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	loc := time.FixedZone("x", 5*3600+1800)
	times := []time.Time{{}, time.Unix(0, 0).UTC(), time.Date(2026, 1, 2, 3, 4, 5, 123456789, loc), time.Now()}
	for _, tm := range times {
		mustAppend(t, j, Entry{Time: tm, Op: OpWrite, Path: "a"})
	}
	if _, err := j.Append(Entry{Time: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), Op: OpWrite, Path: "a"}); err == nil {
		t.Error("year 10000 accepted")
	}
	if s := mustAppend(t, j, w("b")); s != 5 {
		t.Errorf("rejected append consumed a seq: next is %d, want 5", s)
	}
	j.Close()
	j = openT(t, p)
	defer j.Close()
	for i, e := range j.Pending()[:4] {
		if !e.Time.Equal(times[i]) {
			t.Errorf("time %d: %v != %v", i, e.Time, times[i])
		}
	}
}

func TestInvalidEntriesRejected(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	defer j.Close()
	bad := []Entry{
		{Op: OpWrite}, {Op: OpCreate}, {Op: OpRemove}, {Op: OpRename, Path: "a"},
		{Op: ""}, {Op: "WRITE", Path: "a"}, {Op: "x", Path: "a"},
		{Op: OpWrite, Path: strings.Repeat("a", 2<<20)},
	}
	for i, e := range bad {
		if s, err := j.Append(e); err == nil {
			t.Errorf("case %d accepted with seq %d: %+v", i, s, e)
		}
	}
	if j.PendingCount() != 0 || j.Mark() != 0 {
		t.Fatal("rejected entries changed state")
	}
	if s := mustAppend(t, j, Entry{Op: OpOverflow}); s != 1 {
		t.Fatalf("seq %d", s)
	}
}

// A record exactly at the line limit round-trips; a Seq of a 9-digit growth etc.
func TestMaxLineBoundary(t *testing.T) {
	p := newPath(t)
	j := openT(t, p)
	// find the longest accepted path by bisection
	lo, hi := 1, 1<<20
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if _, err := entryLine(Entry{Seq: 1, Op: OpWrite, Path: strings.Repeat("a", mid)}); err == nil {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	mustAppend(t, j, Entry{Op: OpWrite, Path: strings.Repeat("a", lo)})
	mustAppend(t, j, w("after"))
	j.Close()
	j = openT(t, p)
	defer j.Close()
	if j.PendingCount() != 2 || j.Damaged() {
		t.Fatalf("max-length record not replayed: pending %d damaged %v", j.PendingCount(), j.Damaged())
	}
}

func TestPerformanceSanity(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30))
	defer j.Close()
	start := time.Now()
	var worst time.Duration
	for i := 0; i < 1000; i++ {
		t0 := time.Now()
		mustAppend(t, j, w("seq"))
		worst = max(worst, time.Since(t0))
	}
	seq := time.Since(start)
	start = time.Now()
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 1000/16+1; i++ {
				mustAppend(t, j, w("par"))
			}
		}()
	}
	wg.Wait()
	par := time.Since(start)
	t.Logf("1000 sequential: %v (%d ns/op, worst %v); 1008 from 16 goroutines: %v (%d ns/op)", seq, seq.Nanoseconds()/1000, worst, par, par.Nanoseconds()/1008)
	// idle append must not wait for a batching timer. A timer would delay
	// every attempt; a slow disk (shared CI runners) delays only some, so
	// judge the fastest of three.
	d := time.Hour
	for i := 0; i < 3; i++ {
		time.Sleep(300 * time.Millisecond)
		t0 := time.Now()
		mustAppend(t, j, w("idle"))
		d = min(d, time.Since(t0))
	}
	t.Logf("idle append latency (best of 3) %v", d)
	if d > 90*time.Millisecond && d > 20*seq/1000 {
		t.Errorf("idle append took %v: looks timer-delayed", d)
	}
}
