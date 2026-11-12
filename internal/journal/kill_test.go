//go:build unix && !solaris && !illumos && !aix

package journal

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func killRound(t *testing.T, path, tag string, compact int64, ack bool, minRun, maxRun time.Duration) (nseq int, maxAck uint64) {
	t.Helper()
	env := []string{"JQ_PATH=" + path, "JQ_TAG=" + tag}
	if compact > 0 {
		env = append(env, "JQ_COMPACT="+strconv.FormatInt(compact, 10))
	}
	if ack {
		env = append(env, "JQ_ACK=1")
	}
	c := startChild(t, "append", env...)
	time.Sleep(minRun + time.Duration(rand.Int63n(int64(maxRun-minRun)+1)))
	c.kill()
	var seqs []uint64
	for l := range c.lines {
		f := strings.Fields(l)
		if len(f) != 2 {
			t.Fatalf("child output %q", l)
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "seq":
			seqs = append(seqs, n)
		case "ack":
			maxAck = max(maxAck, n)
		default:
			t.Fatalf("child output %q", l)
		}
	}
	j, err := Open(path)
	if err != nil {
		t.Fatalf("Open after kill -9: %v", err)
	}
	defer j.Close()
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Errorf("leftover .tmp after Open")
	}
	if j.Damaged() {
		t.Errorf("Damaged() after kill -9")
	}
	pend := j.Pending()
	have := map[uint64]bool{}
	var prev uint64
	for _, e := range pend {
		if e.Seq <= prev {
			t.Fatalf("pending not strictly increasing: %d after %d", e.Seq, prev)
		}
		prev = e.Seq
		have[e.Seq] = true
	}
	seen := map[uint64]bool{}
	for _, s := range seqs {
		if seen[s] {
			t.Fatalf("child reported seq %d twice", s)
		}
		seen[s] = true
		if s > maxAck && !have[s] {
			// An Ack may be durable although the child was killed before it
			// printed it, so with acks a missing entry is only legitimate
			// when it lies below the first pending entry.
			if !ack || len(pend) > 0 && s > pend[0].Seq {
				t.Fatalf("acknowledged seq %d (maxAck %d) missing after kill -9; pending %d entries, first %v", s, maxAck, len(pend), pend[:min(1, len(pend))])
			}
		}
	}
	if len(pend) > 0 && !ack && len(seqs) > 0 {
		// all reported must be there (checked above); journal may hold a few unreported ones
	}
	if m := j.Mark(); len(seqs) > 0 && m < maxU(seqs) {
		t.Errorf("Mark %d below reported seq %d", m, maxU(seqs))
	}
	if _, err := j.Append(w("after")); err != nil {
		t.Fatal(err)
	}
	return len(seqs), maxAck
}

func maxU(s []uint64) (m uint64) {
	for _, v := range s {
		m = max(m, v)
	}
	return
}

func TestKill9(t *testing.T) {
	n := 40
	if testing.Short() {
		n = 8
	}
	if v, _ := strconv.Atoi(os.Getenv("JQ_KILL_N")); v > 0 { // JQ_KILL_N=200 for a longer soak
		n = v
	}
	for _, v := range []struct {
		name    string
		compact int64
		ack     bool
	}{{"plain", 0, false}, {"compacting", 2048, false}, {"acking", 0, true}, {"compacting+acking", 2048, true}} {
		t.Run(v.name, func(t *testing.T) {
			total := 0
			for i := 0; i < n; i++ {
				p := filepath.Join(t.TempDir(), "j", "p.jsonl")
				k, _ := killRound(t, p, "r", v.compact, v.ack, 30*time.Millisecond, 250*time.Millisecond)
				total += k
			}
			t.Logf("%d kill rounds, %d acknowledged appends verified", n, total)
		})
	}
}

// Repeated kills against the same journal file, with compaction.
func TestKill9ReusedFile(t *testing.T) {
	n := 25
	if testing.Short() {
		n = 6
	}
	p := filepath.Join(t.TempDir(), "j", "p.jsonl")
	var prev []Entry
	var prevMark uint64
	for i := 0; i < n; i++ {
		killRound(t, p, fmt.Sprintf("it%d", i), 4096, false, 20*time.Millisecond, 150*time.Millisecond)
		j, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		cur := j.Pending()
		mark := j.Mark()
		j.Close()
		if mark <= prevMark {
			t.Fatalf("mark went %d -> %d", prevMark, mark)
		}
		// No Acks here, so an entry may only vanish by compaction coalescing it
		// into a later identical change (same Op, Path, OldPath, IsDir; the
		// helper's final "after" append repeats the same path every round).
		bySeq := map[uint64]Entry{}
		for _, e := range cur {
			bySeq[e.Seq] = e
		}
		for _, e := range prev {
			if c, ok := bySeq[e.Seq]; ok {
				if c.Path != e.Path || c.Op != e.Op {
					t.Fatalf("round %d: entry changed: %v -> %v", i, e, c)
				}
				continue
			}
			superseded := false
			for _, c := range cur {
				if c.Seq > e.Seq && c.Op == e.Op && c.Path == e.Path && c.OldPath == e.OldPath && c.IsDir == e.IsDir {
					superseded = true
					break
				}
			}
			if !superseded {
				t.Fatalf("round %d: entry %v lost without ack and not coalesced", i, e)
			}
		}
		prev, prevMark = cur, mark
	}
}

func TestSeparateProcessLock(t *testing.T) {
	for _, compact := range []string{"", "1"} {
		p := filepath.Join(t.TempDir(), "j", "p.jsonl")
		c := startChild(t, "hold", "JQ_PATH="+p, "JQ_COMPACT="+compact)
		c.waitLine(t, "ready")
		for i := 0; i < 3; i++ {
			if _, err := Open(p); err == nil || !errorsIs(err, ErrLocked) {
				t.Fatalf("compact=%q: second Open from parent: %v", compact, err)
			}
		}
		// a second child must also be refused
		c2 := startChild(t, "hold", "JQ_PATH="+p)
		c2.waitLine(t, "openerr")
		c2.kill()
		c.kill() // SIGKILL: kernel drops flock
		j, err := Open(p)
		if err != nil {
			t.Fatalf("Open after holder SIGKILL: %v", err)
		}
		if j.PendingCount() != 50 {
			t.Fatalf("pending %d", j.PendingCount())
		}
		j.Close()
		// clean exit path
		c = startChild(t, "hold", "JQ_PATH="+p)
		c.waitLine(t, "ready")
		c.stdin.Close()
		<-c.done
		c.cmd.Wait()
		j, err = Open(p)
		if err != nil {
			t.Fatalf("Open after holder Close: %v", err)
		}
		j.Close()
	}
}

func TestPermissions(t *testing.T) {
	for _, um := range []string{"0", "077", "022"} {
		root := t.TempDir()
		p := filepath.Join(root, "newdir", "sub", "p.jsonl")
		c := startChild(t, "umask", "JQ_PATH="+p, "JQ_UMASK="+um)
		c.waitLine(t, "done")
		c.cmd.Wait()
		chk := func(path string, want os.FileMode) {
			st, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm() != want {
				t.Errorf("umask %s: %s mode %o want %o", um, path, st.Mode().Perm(), want)
			}
		}
		chk(p, 0o600)
		chk(filepath.Dir(p), 0o700)
		chk(filepath.Join(root, "newdir"), 0o700)
	}
	// pre-existing loose file is not tightened: observation
	p := filepath.Join(t.TempDir(), "p.jsonl")
	os.WriteFile(p, nil, 0o644)
	j := openT(t, p)
	j.Close()
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("pre-existing journal with mode %o is left as is (not tightened to 0600)", st.Mode().Perm())
	}
}
