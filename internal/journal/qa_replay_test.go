package journal

import (
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rl(js string) string { return fmt.Sprintf("%08x %s\n", crc32.ChecksumIEEE([]byte(js)), js) }
func ent(s uint64, p string) string {
	return rl(fmt.Sprintf(`{"s":%d,"t":"2026-01-01T00:00:00Z","o":"write","p":%q,"op":"","d":false}`, s, p))
}
func ack(n uint64) string  { return rl(fmt.Sprintf(`{"ack":%d}`, n)) }
func base(n uint64) string { return rl(fmt.Sprintf(`{"base":%d}`, n)) }

func seqsOf(es []Entry) []uint64 {
	var o []uint64
	for _, e := range es {
		o = append(o, e.Seq)
	}
	return o
}

func eq(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCraftedFiles(t *testing.T) {
	big := strings.Repeat("x", 2<<20)
	tests := []struct {
		name    string
		content string
		pending []uint64
		damaged int    // -1 any, 0 false, 1 true
		next    uint64 // expected seq of next Append (0 = don't check)
	}{
		{"empty", "", nil, 0, 1},
		{"only newline", "\n", nil, 1, 1},
		{"only base", base(7), nil, 0, 8},
		{"base above later entry", base(10) + ent(3, "a"), nil, -1, 11},
		{"ack above all entries", ent(1, "a") + ent(2, "b") + ack(100), nil, 0, 101},
		{"ack below base", base(10) + ent(11, "a") + ack(5), []uint64{11}, 0, 12},
		{"entry after covering ack", ent(1, "a") + ack(5) + ent(3, "b"), nil, -1, 6},
		{"dup seq different content", ent(1, "first") + ent(1, "second"), []uint64{1}, 1, 2},
		{"seq backwards", ent(5, "a") + ent(3, "b"), []uint64{3, 5}, 1, 6},
		{"seq 0", rl(`{"s":0,"t":"2026-01-01T00:00:00Z","o":"write","p":"a","op":"","d":false}`) + ent(2, "b"), []uint64{2}, 1, 3},
		{"unknown fields", rl(`{"s":1,"t":"2026-01-01T00:00:00Z","o":"write","p":"a","op":"","d":false,"zzz":[1,2]}`), []uint64{1}, 0, 2},
		{"array json", rl(`[1,2]`) + ent(1, "a"), []uint64{1}, 1, 2},
		{"null json", rl(`null`) + ent(1, "a"), []uint64{1}, 1, 2},
		{"number json", rl(`5`) + ent(1, "a"), []uint64{1}, 1, 2},
		{"ack and entry", rl(`{"s":1,"o":"write","p":"a","ack":1}`) + ent(2, "b"), []uint64{2}, 1, 3},
		{"missing space", strings.Replace(ent(1, "a"), " ", "", 1) + ent(2, "b"), []uint64{2}, 1, 3},
		{"uppercase crc", strings.ToUpper(ent(1, "a")[:8]) + ent(1, "a")[8:] + ent(2, "b"), nil, -1, 0},
		{"crlf", strings.ReplaceAll(ent(1, "a")+ent(2, "b"), "\n", "\r\n"), nil, -1, 0},
		{"nul bytes", "\x00\x00\x00\x00\n" + ent(1, "a"), []uint64{1}, 1, 2},
		{"nul line at end", ent(1, "a") + "\x00\x00\x00", []uint64{1}, 0, 2},
		{"2MiB mid", ent(1, "a") + big + "\n" + ent(2, "b"), []uint64{1, 2}, 1, 3},
		{"2MiB end", ent(1, "a") + big + "\n", []uint64{1}, 1, 2},
		{"2MiB end no newline", ent(1, "a") + big, []uint64{1}, 0, 2},
		{"one huge line", big, nil, 0, 1},
		{"garbage", "\xff\xfe\x01\x02garbage\n\x00\x00\n", nil, -1, 1},
		{"leading garbage then good", "garbage\n" + ent(1, "a"), []uint64{1}, 1, 2},
		{"trailing newline-terminated bad last line", ent(1, "a") + "0badc0de {}\n", []uint64{1}, 1, 2},
		{"entry unknown op", rl(`{"s":1,"t":"2026-01-01T00:00:00Z","o":"bogus","p":"a","op":"","d":false}`) + ent(2, "b"), []uint64{2}, 1, 3},
		{"entry empty path write (valid CRC)", rl(`{"s":1,"t":"2026-01-01T00:00:00Z","o":"write","p":"","op":"","d":false}`), nil, -1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := newPath(t)
			os.MkdirAll(filepath.Dir(p), 0o700)
			os.WriteFile(p, []byte(tc.content), 0o600)
			j, err := Open(p)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer j.Close()
			// Damage records one OpOverflow entry; compare the rest.
			var real []Entry
			overflows := 0
			for _, e := range j.Pending() {
				if e.Op == OpOverflow {
					overflows++
				} else {
					real = append(real, e)
				}
			}
			if (overflows == 1) != j.Damaged() || overflows > 1 {
				t.Errorf("overflow entries %d, Damaged=%v", overflows, j.Damaged())
			}
			got := seqsOf(real)
			if tc.pending != nil || tc.name == "empty" {
				if !eq(got, tc.pending) {
					t.Errorf("pending %v want %v", got, tc.pending)
				}
			} else if len(got) > 0 {
				t.Logf("pending %v", got)
			}
			if tc.damaged >= 0 && j.Damaged() != (tc.damaged == 1) {
				t.Errorf("Damaged=%v", j.Damaged())
			}
			t.Logf("damaged=%v pending=%v", j.Damaged(), got)
			s, err := j.Append(w("new"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.next != 0 && s != tc.next+uint64(overflows) {
				t.Errorf("next seq %d want %d", s, tc.next+uint64(overflows))
			}
			for _, g := range got {
				if s <= g {
					t.Errorf("new seq %d <= existing %d", s, g)
				}
			}
			j.Close()
			j2 := openT(t, p)
			defer j2.Close()
			n := 0
			for _, e := range j2.Pending() {
				if e.Op != OpOverflow {
					n++
				}
			}
			if n != len(got)+1 {
				t.Errorf("after reopen %d pending, want %d", n, len(got)+1)
			}
		})
	}
}

func TestSeqExhaustion(t *testing.T) {
	for _, content := range []string{ent(math.MaxUint64, "a"), ack(math.MaxUint64), base(math.MaxUint64)} {
		p := newPath(t)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte(content), 0o600)
		j := openT(t, p)
		s, err := j.Append(w("b"))
		if err == nil {
			t.Errorf("Append after seq MaxUint64 returned seq %d without error (wrapped, seq reuse)", s)
		}
		j.Close()
	}
}

// Build a journal with entries, acks, a compaction and more entries, then cut
// it at every byte offset.
func TestTruncateEveryOffsetWithBaseAndAck(t *testing.T) {
	p := newPath(t)
	j := openT(t, p, WithCompactSize(1<<30))
	for i := 0; i < 6; i++ {
		mustAppend(t, j, Entry{Time: time.Unix(int64(i), 0).UTC(), Op: OpWrite, Path: fmt.Sprintf("f%d", i%3)})
	}
	if err := j.Ack(2); err != nil {
		t.Fatal(err)
	}
	if err := j.Compact(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		mustAppend(t, j, Entry{Time: time.Now(), Op: OpCreate, Path: fmt.Sprintf("n%d", i), IsDir: i%2 == 0})
	}
	j.Ack(8)
	mustAppend(t, j, Entry{Time: time.Now(), Op: OpRename, Path: "b", OldPath: "a"})
	j.Close()
	full, _ := os.ReadFile(p)
	// complete-record boundaries
	type rec struct {
		end int
		seq uint64
		ack uint64
		ent bool
	}
	var recs []rec
	off := 0
	for _, ln := range bytes.SplitAfter(full, []byte("\n")) {
		if len(ln) == 0 {
			continue
		}
		off += len(ln)
		r, ok := parseLine(ln[:len(ln)-1])
		if !ok {
			t.Fatal("full file has bad line")
		}
		switch {
		case r.Ack != nil:
			recs = append(recs, rec{end: off, ack: *r.Ack})
		case r.Base != nil:
			recs = append(recs, rec{end: off, ack: *r.Base})
		default:
			recs = append(recs, rec{end: off, seq: r.S, ent: true})
		}
	}
	var lastAckAcrossCuts uint64
	for cut := 0; cut <= len(full); cut++ {
		var wantAck uint64
		var seqs []uint64
		for _, r := range recs {
			if r.end > cut {
				break
			}
			if r.ent {
				seqs = append(seqs, r.seq)
			} else {
				wantAck = max(wantAck, r.ack)
			}
		}
		var want []uint64
		for _, s := range seqs {
			if s > wantAck {
				want = append(want, s)
			}
		}
		cp := filepath.Join(t.TempDir(), "c.jsonl")
		os.WriteFile(cp, full[:cut], 0o600)
		jj, err := Open(cp)
		if err != nil {
			t.Fatalf("cut %d: %v", cut, err)
		}
		if got := seqsOf(jj.Pending()); !eq(got, want) {
			t.Fatalf("cut %d: pending %v want %v", cut, got, want)
		}
		if jj.Damaged() {
			t.Errorf("cut %d: torn tail reported as Damaged", cut)
		}
		if wantAck < lastAckAcrossCuts {
			t.Fatalf("cut %d: ack went backwards", cut)
		}
		lastAckAcrossCuts = wantAck
		if s, err := jj.Append(w("z")); err != nil || (len(seqs) > 0 && s <= seqs[len(seqs)-1]) {
			t.Fatalf("cut %d: append %d %v", cut, s, err)
		}
		jj.Close()
	}
}

func FuzzOpen(f *testing.F) {
	f.Add([]byte(""))
	f.Add([]byte(ent(1, "a") + ent(2, "b") + ack(1)))
	f.Add([]byte(base(3) + ent(4, "x") + "garbage"))
	f.Add([]byte(ent(1, "a") + "\n\n\x00" + ent(2, "b")[:20]))
	f.Fuzz(func(t *testing.T, data []byte) {
		p := filepath.Join(t.TempDir(), "f.jsonl")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		// Independent replay of the untouched file: how many overflow entries
		// are already pending, and would the exhausted-seq error be expected.
		pre := 0
		{
			rf, err := os.Open(p)
			if err != nil {
				t.Fatal(err)
			}
			rp, err := replay(rf)
			rf.Close()
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range rp.entries {
				if e.Op == OpOverflow {
					pre++
				}
			}
			if rp.damaged && rp.maxSeq == math.MaxUint64 {
				if j, err := Open(p); !errors.Is(err, ErrSeqExhausted) {
					if err == nil {
						j.Close()
					}
					t.Fatalf("damaged file at exhausted seq: Open err %v", err)
				}
				return
			}
		}
		j, err := Open(p, WithCompactSize(1<<40), WithCompactDead(1<<30))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		pend := j.Pending()
		var prev uint64
		over := 0
		for i, e := range pend {
			if i > 0 && e.Seq <= prev {
				t.Fatalf("pending not strictly increasing")
			}
			prev = e.Seq
			if e.Op == OpOverflow {
				over++
			}
		}
		wantOver := pre
		if j.Damaged() {
			wantOver++
		}
		if over != wantOver {
			t.Fatalf("damaged=%v: %d overflow entries pending, want %d (%d before Open)", j.Damaged(), over, wantOver, pre)
		}
		if j.Damaged() && (len(pend) == 0 || pend[len(pend)-1].Op != OpOverflow || pend[len(pend)-1].Seq != j.Mark()) {
			t.Fatalf("damage not recorded as the last durable entry")
		}
		s, err := j.Append(Entry{Time: time.Unix(5, 0).UTC(), Op: OpWrite, Path: "new"})
		if j.Mark() == math.MaxUint64 || errors.Is(err, ErrSeqExhausted) {
			if !errors.Is(err, ErrSeqExhausted) {
				t.Fatalf("Append at exhausted seq: %d %v", s, err)
			}
			j.Close()
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range pend {
			if s <= e.Seq {
				t.Fatalf("new seq %d <= %d", s, e.Seq)
			}
		}
		j.Close()
		j2, err := Open(p, WithCompactSize(1<<40), WithCompactDead(1<<30))
		if err != nil {
			t.Fatal(err)
		}
		defer j2.Close()
		got := j2.Pending()
		want := len(pend) + 1
		if j2.Damaged() {
			want++ // one more overflow while the corruption is still in the file
		}
		if len(got) != want {
			t.Fatalf("reopen: %d pending want %d (damaged=%v)", len(got), want, j2.Damaged())
		}
		for i, e := range pend {
			g := got[i]
			if g.Seq != e.Seq || g.Op != e.Op || g.Path != e.Path || g.OldPath != e.OldPath || g.IsDir != e.IsDir {
				t.Fatalf("reopen: entry %d changed", i)
			}
		}
		if got[len(pend)].Seq != s {
			t.Fatalf("new entry missing")
		}
		if j2.Damaged() && got[len(got)-1].Op != OpOverflow {
			t.Fatalf("second overflow missing")
		}
	})
}
