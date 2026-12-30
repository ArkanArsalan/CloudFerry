package journal

// On-disk format
//
// One record per line:
//
//	<8 lowercase hex digits: CRC-32 (IEEE) of the JSON bytes> <JSON>\n
//
// Three record kinds, told apart by their JSON keys:
//
//	entry: {"s":SEQ,"t":TIME,"o":OP,"p":PATH,"op":OLDPATH,"d":ISDIR}
//	ack:   {"ack":N}   every entry with seq <= N is cleared
//	base:  {"base":N}  first line of a compacted file; seq <= N are cleared
//
// Example (a compacted file with one more entry appended):
//
//	e961d639 {"base":1}
//	61521192 {"s":2,"t":"2026-11-12T10:00:00Z","o":"rename","p":"b.txt","op":"a.txt","d":false}
//	094690ae {"s":3,"t":"2026-11-12T10:00:00Z","o":"overflow","p":"","op":"","d":false}
//
// A file may end in a torn line (an unterminated last line, no newline); Open
// discards it. A bad line that is newline-terminated, or any bad line followed
// by a good record, is damage: Open skips it and records an OpOverflow entry.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// Op is the kind of local change an Entry records.
type Op string

const (
	OpCreate   Op = "create"
	OpWrite    Op = "write"
	OpRemove   Op = "remove"
	OpRename   Op = "rename"   // Path = new name, OldPath = old name
	OpOverflow Op = "overflow" // watcher lost events: "unknown changes", Path is ""
)

// Entry is one recorded local change.
type Entry struct {
	// Seq is assigned by the journal and strictly increasing; it is never
	// reused for a durable record. (A seq whose write failed or was torn may be
	// reused after a reopen; that is harmless because Mark only returns
	// durable seqs.)
	Seq     uint64
	Time    time.Time // set by the caller
	Op      Op
	Path    string // relative to the pair root, slash-separated
	OldPath string // only for rename
	IsDir   bool
}

var (
	// ErrLocked is returned by Open when another holder has the journal.
	ErrLocked = errors.New("journal: already open by another process or handle")
	// ErrClosed is returned by calls on a closed journal.
	ErrClosed = errors.New("journal: closed")
	// ErrAckBeyond is returned by Ack when upTo exceeds the highest written seq.
	ErrAckBeyond = errors.New("journal: ack beyond highest written sequence")
	// ErrSeqExhausted is returned by Append when no sequence number is left.
	ErrSeqExhausted = errors.New("journal: sequence numbers exhausted")
	// ErrPathEncoding is returned by Append for a Path or OldPath that is not
	// valid UTF-8 (the on-disk JSON cannot carry it faithfully).
	ErrPathEncoding = errors.New("journal: path is not valid UTF-8")
)

const (
	maxLine          = 1 << 20 // longest accepted line, newline excluded
	defaultCompactSz = 1 << 20
	defaultDeadMax   = 10000
)

// Option configures Open.
type Option func(*Journal)

// WithCompactSize sets the file size above which compaction runs (default 1 MiB).
func WithCompactSize(n int64) Option { return func(j *Journal) { j.compactSize = n } }

// WithCompactDead sets the number of dead records (acknowledged entries and
// ack records) that triggers compaction (default 10000).
func WithCompactDead(n int) Option { return func(j *Journal) { j.deadMax = n } }

// record is the JSON shape of every line.
type record struct {
	S    uint64    `json:"s,omitempty"`
	T    time.Time `json:"t"`
	O    Op        `json:"o,omitempty"`
	P    string    `json:"p"`
	OP   string    `json:"op"`
	D    bool      `json:"d"`
	Ack  *uint64   `json:"ack,omitempty"`
	Base *uint64   `json:"base,omitempty"`
}

type entryJSON struct {
	S  uint64    `json:"s"`
	T  time.Time `json:"t"`
	O  Op        `json:"o"`
	P  string    `json:"p"`
	OP string    `json:"op"`
	D  bool      `json:"d"`
}

type request struct {
	data    []byte // encoded line(s); nil for a compact request
	entry   *Entry // set for appends
	ack     uint64 // set for acks
	compact bool
	done    chan error
}

// Journal is an append-only, crash-safe log of pending local changes.
type Journal struct {
	path        string
	compactSize int64
	deadMax     int

	mu      sync.Mutex
	cond    *sync.Cond
	queue   []*request
	nextSeq uint64
	durable uint64 // highest seq durably written (Mark)
	acked   uint64
	pending []Entry // sorted by Seq
	err     error   // failed state
	closed  bool
	damaged bool

	// Owned by the writer goroutine once it runs.
	f        *os.File
	size     int64
	records  int
	baseSize int64

	wdone     chan struct{}
	closeOnce sync.Once
	closeErr  error
}

func validOp(o Op) bool {
	switch o {
	case OpCreate, OpWrite, OpRemove, OpRename, OpOverflow:
		return true
	}
	return false
}

func encodeLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	line := make([]byte, 0, len(b)+10)
	line = fmt.Appendf(line, "%08x ", crc32.ChecksumIEEE(b))
	line = append(line, b...)
	line = append(line, '\n')
	if len(line) > maxLine {
		return nil, errors.New("journal: record too long")
	}
	return line, nil
}

func entryLine(e Entry) ([]byte, error) {
	return encodeLine(entryJSON{e.Seq, e.Time, e.Op, e.Path, e.OldPath, e.IsDir})
}

// parseLine decodes one line (without its newline). ok is false for anything
// that is not a complete, checksummed, well-formed record.
func parseLine(line []byte) (rec record, ok bool) {
	if len(line) < 10 || line[8] != ' ' {
		return rec, false
	}
	sum, err := strconv.ParseUint(string(line[:8]), 16, 32)
	if err != nil {
		return rec, false
	}
	body := line[9:]
	if crc32.ChecksumIEEE(body) != uint32(sum) {
		return rec, false
	}
	if err := json.Unmarshal(body, &rec); err != nil {
		return rec, false
	}
	kinds := 0
	if rec.S != 0 {
		kinds++
		if !validOp(rec.O) {
			return rec, false
		}
	}
	if rec.Ack != nil {
		kinds++
	}
	if rec.Base != nil {
		kinds++
	}
	return rec, kinds == 1
}

// readLine reads one line. n is the number of bytes consumed including the
// newline; nl says whether a newline ended it; tooLong lines return no data.
func readLine(r *bufio.Reader) (line []byte, n int, nl, tooLong bool, err error) {
	var out []byte
	for {
		chunk, e := r.ReadSlice('\n')
		n += len(chunk)
		if !tooLong {
			if len(out)+len(chunk) > maxLine+1 {
				tooLong, out = true, nil
			} else {
				out = append(out, chunk...)
			}
		}
		switch {
		case e == bufio.ErrBufferFull:
			continue
		case e == io.EOF:
			if n == 0 {
				return nil, 0, false, false, io.EOF
			}
			return out, n, false, tooLong, nil
		case e != nil:
			return nil, n, false, false, e
		}
		if !tooLong {
			out = out[:len(out)-1]
		}
		return out, n, true, tooLong, nil
	}
}

type replayed struct {
	entries []Entry
	acked   uint64
	maxSeq  uint64
	goodEnd int64
	total   int64
	records int
	damaged bool
}

// replay reads the whole journal. A bad line followed by a good record is
// damage and is skipped; an unterminated bad last line is a torn tail, a
// newline-terminated bad last line is damage. Either way goodEnd < total.
func replay(f *os.File) (*replayed, error) {
	rp := &replayed{}
	r := bufio.NewReaderSize(f, 64<<10)
	var off int64
	bad := 0
	lastBadNL := false
	seen := map[uint64]bool{}
	var prev uint64
	for {
		line, n, nl, tooLong, err := readLine(r)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		off += int64(n)
		rec, ok := parseLine(line)
		if !nl || tooLong || !ok {
			bad++
			lastBadNL = nl
			continue
		}
		if bad > 0 {
			rp.damaged = true
			bad = 0
		}
		rp.goodEnd = off
		rp.records++
		switch {
		case rec.Ack != nil:
			rp.acked = max(rp.acked, *rec.Ack)
			rp.maxSeq = max(rp.maxSeq, *rec.Ack)
		case rec.Base != nil:
			rp.acked = max(rp.acked, *rec.Base)
			rp.maxSeq = max(rp.maxSeq, *rec.Base)
		default:
			if rec.S <= prev {
				rp.damaged = true
			}
			prev = max(prev, rec.S)
			rp.maxSeq = max(rp.maxSeq, rec.S)
			if seen[rec.S] {
				continue
			}
			seen[rec.S] = true
			rp.entries = append(rp.entries, Entry{Seq: rec.S, Time: rec.T, Op: rec.O, Path: rec.P, OldPath: rec.OP, IsDir: rec.D})
		}
	}
	// Only an unterminated last line is a torn tail. Any other bad line
	// (mid-file, or newline-terminated at the end) is damage.
	if bad > 1 || (bad == 1 && lastBadNL) {
		rp.damaged = true
	}
	rp.total = off
	sort.SliceStable(rp.entries, func(a, b int) bool { return rp.entries[a].Seq < rp.entries[b].Seq })
	i := sort.Search(len(rp.entries), func(i int) bool { return rp.entries[i].Seq > rp.acked })
	rp.entries = rp.entries[i:]
	return rp, nil
}

// mkdirAll creates dir and makes every new directory entry durable by
// fsyncing the parent of each directory it created.
func mkdirAll(dir string) error {
	var created []string
	for d := dir; ; {
		if _, err := os.Stat(d); err == nil {
			break
		}
		created = append(created, d)
		p := filepath.Dir(d)
		if p == d {
			break
		}
		d = p
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, d := range created {
		if err := syncDir(filepath.Dir(d)); err != nil {
			return err
		}
	}
	return nil
}

const openAttempts = 10

// testHookBeforeLock lets tests run code between opening the file and locking
// it, to simulate a compaction landing in that window. Always nil in production.
var testHookBeforeLock func()

// openLocked opens path, takes the lock and verifies that the locked file is
// still the file at path. A compaction renames a new file over the journal and
// then closes the old one, which releases its lock; an Open that had opened the
// old inode could otherwise lock it afterwards and write to an orphan. Nothing
// touches the file before this check passes.
func openLocked(path string) (*os.File, error) {
	for range openAttempts {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return nil, fmt.Errorf("journal: %w", err)
		}
		if testHookBeforeLock != nil {
			testHookBeforeLock()
		}
		if err := lockFile(f); err != nil {
			f.Close()
			if errors.Is(err, ErrLocked) {
				return nil, fmt.Errorf("%w: %s", ErrLocked, path)
			}
			return nil, fmt.Errorf("journal: lock %s: %w", path, err)
		}
		fi, err1 := f.Stat()
		pi, err2 := os.Stat(path)
		if err1 == nil && err2 == nil && os.SameFile(fi, pi) {
			return f, nil
		}
		f.Close()
	}
	return nil, fmt.Errorf("journal: %s was replaced repeatedly while opening", path)
}

// Open opens or creates the journal at path, replays it and starts the writer.
// A torn tail is truncated away. If replay finds other damage, Open durably
// appends one OpOverflow entry so the damage survives restarts and compaction
// until an Ack covers it; Damaged reports it for this handle.
func Open(path string, opts ...Option) (*Journal, error) {
	j := &Journal{path: path, compactSize: defaultCompactSz, deadMax: defaultDeadMax}
	for _, o := range opts {
		o(j)
	}
	j.cond = sync.NewCond(&j.mu)
	dir := filepath.Dir(path)
	if err := mkdirAll(dir); err != nil {
		return nil, fmt.Errorf("journal: %w", err)
	}
	f, err := openLocked(path)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Journal, error) {
		// After a successful compaction rename j.f is the new file and the
		// original handle is already closed; close whichever is current.
		if j.f != nil {
			j.f.Close()
		} else {
			f.Close()
		}
		return nil, fmt.Errorf("journal: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		return fail(err)
	}
	// Only the verified lock holder may delete a leftover compaction file.
	if err := os.Remove(path + ".tmp"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	rp, err := replay(f)
	if err != nil {
		return fail(err)
	}
	if rp.damaged && rp.maxSeq+1 == 0 {
		return fail(ErrSeqExhausted) // before any modification of the file
	}
	if rp.goodEnd < rp.total {
		if err := f.Truncate(rp.goodEnd); err != nil {
			return fail(err)
		}
		if err := f.Sync(); err != nil {
			return fail(err)
		}
	}
	if err := syncDir(dir); err != nil {
		return fail(err)
	}
	j.f = f
	j.size = rp.goodEnd
	j.baseSize = rp.goodEnd
	j.records = rp.records
	j.pending = rp.entries
	j.acked = rp.acked
	j.damaged = rp.damaged
	j.nextSeq = rp.maxSeq + 1
	j.durable = rp.maxSeq
	if rp.damaged {
		e := Entry{Seq: j.nextSeq, Time: time.Now().UTC(), Op: OpOverflow}
		line, err := entryLine(e)
		if err != nil {
			return fail(err)
		}
		if _, err := f.Write(line); err != nil {
			return fail(err)
		}
		if err := f.Sync(); err != nil {
			return fail(err)
		}
		j.pending = append(j.pending, e)
		j.nextSeq++
		j.durable = e.Seq
		j.size += int64(len(line))
		j.records++
		// Rewrite the file so the bad lines are gone and are not reported
		// again on the next Open. A compaction failure that put the journal
		// into the failed state (directory fsync failed after the rename, so
		// the rename is not durable) makes Open fail. A failure before the
		// rename leaves the journal not failed and the old file intact; the
		// overflow entry is already durable, so that is non-fatal and the
		// damage is simply reported again.
		if err := j.compact(); err != nil {
			j.mu.Lock()
			bad := j.err != nil
			j.mu.Unlock()
			if bad {
				return fail(err)
			}
		}
	}
	j.wdone = make(chan struct{})
	go j.run()
	return j, nil
}

// enqueue queues r behind everything already queued and returns the channel
// that will carry its result. The caller holds j.mu, then unlocks it and waits
// on the channel.
func (j *Journal) enqueue(r *request) chan error {
	r.done = make(chan error, 1)
	j.queue = append(j.queue, r)
	j.cond.Signal()
	return r.done
}

func (j *Journal) usable() error {
	if j.closed {
		return ErrClosed
	}
	return j.err
}

// Append records e and returns its sequence number once it is durable. The
// seq is never reused for a durable record (a seq whose write failed may be
// reused after a reopen; harmless, since Mark only returns durable seqs).
// It returns ErrSeqExhausted, consuming nothing, when no seq is left, and
// ErrPathEncoding for a Path or OldPath that is not valid UTF-8; a caller
// (the watcher) that meets such a name should record an OpOverflow entry
// instead.
func (j *Journal) Append(e Entry) (uint64, error) {
	if !validOp(e.Op) || (e.Op != OpOverflow && e.Path == "") || (e.Op == OpRename && e.OldPath == "") {
		return 0, fmt.Errorf("journal: invalid entry (op %q, path %q)", e.Op, e.Path)
	}
	if !utf8.ValidString(e.Path) || !utf8.ValidString(e.OldPath) {
		return 0, fmt.Errorf("%w: %q", ErrPathEncoding, e.Path)
	}
	j.mu.Lock()
	if err := j.usable(); err != nil {
		j.mu.Unlock()
		return 0, err
	}
	if j.nextSeq == 0 { // wrapped
		j.mu.Unlock()
		return 0, ErrSeqExhausted
	}
	e.Seq = j.nextSeq
	line, err := entryLine(e)
	if err != nil {
		j.mu.Unlock()
		return 0, err
	}
	j.nextSeq++ // consumed even if the write later fails
	done := j.enqueue(&request{data: line, entry: &e})
	j.mu.Unlock()
	if err := <-done; err != nil {
		return 0, err
	}
	return e.Seq, nil
}

// Mark returns the highest sequence number durably written so far.
//
// Contract for the syncer: take m := Mark() before starting a sync, before any
// listing. Read Pending() entries with Seq <= m for that sync. Call Ack(m)
// only after the sync succeeded, with that same m; never call Mark again at
// the end. On failure do not Ack. Mark may include an entry whose Append has
// not yet returned to its caller; that is safe, the entry is already durable.
func (j *Journal) Mark() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.durable
}

// Ack clears every entry with Seq <= upTo, durably. Call it only after a
// successful sync and with the m from the Mark taken before that sync began
// (see Mark). upTo beyond the highest
// written sequence is an error; an upTo at or below the current position is a
// no-op.
func (j *Journal) Ack(upTo uint64) error {
	j.mu.Lock()
	if err := j.usable(); err != nil {
		j.mu.Unlock()
		return err
	}
	if upTo > j.durable {
		j.mu.Unlock()
		return fmt.Errorf("%w: %d > %d", ErrAckBeyond, upTo, j.durable)
	}
	if upTo <= j.acked {
		j.mu.Unlock()
		return nil
	}
	line, err := encodeLine(struct {
		Ack uint64 `json:"ack"`
	}{upTo})
	if err != nil {
		j.mu.Unlock()
		return err
	}
	done := j.enqueue(&request{data: line, ack: upTo})
	j.mu.Unlock()
	return <-done
}

// Compact rewrites the journal with only the pending entries (coalesced).
func (j *Journal) Compact() error {
	j.mu.Lock()
	if err := j.usable(); err != nil {
		j.mu.Unlock()
		return err
	}
	done := j.enqueue(&request{compact: true})
	j.mu.Unlock()
	return <-done
}

// Pending returns the not-yet-acknowledged entries in seq order. Entries are
// change hints. Compaction keeps only the newest entry for each identical
// change, so use the set of paths and the last op for each path; entries may
// disappear without an Ack.
func (j *Journal) Pending() []Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]Entry(nil), j.pending...)
}

// Snapshot returns the highest durable sequence number and the pending
// entries, read together under one lock. It copies the pending entries: call
// it at start, not per query.
func (j *Journal) Snapshot() (mark uint64, pending []Entry) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.durable, append([]Entry(nil), j.pending...)
}

// PendingCount returns the number of pending entries.
func (j *Journal) PendingCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.pending)
}

// Damaged reports whether Open found corruption other than a torn tail. The
// caller should treat it as "unknown changes". It stays true for the life of
// this handle. Open has already recorded an OpOverflow entry for it, which
// survives compaction and restarts until an Ack covers it.
func (j *Journal) Damaged() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.damaged
}

// Close flushes everything queued, releases the lock and makes later calls
// fail. It is idempotent.
func (j *Journal) Close() error {
	j.closeOnce.Do(func() {
		j.mu.Lock()
		j.closed = true
		j.cond.Broadcast()
		j.mu.Unlock()
		<-j.wdone
		j.closeErr = j.f.Close()
	})
	return j.closeErr
}

// run is the single writer goroutine: group commit. It takes everything
// queued, writes it with one write call, fsyncs once, then wakes all waiters.
func (j *Journal) run() {
	defer close(j.wdone)
	for {
		j.mu.Lock()
		for len(j.queue) == 0 && !j.closed {
			j.cond.Wait()
		}
		if len(j.queue) == 0 {
			j.mu.Unlock()
			return
		}
		batch := j.queue
		j.queue = nil
		failed := j.err
		j.mu.Unlock()
		j.process(batch, failed)
	}
}

func (j *Journal) fail(err error) error {
	err = fmt.Errorf("journal: failed: %w", err)
	j.mu.Lock()
	if j.err == nil {
		j.err = err
	}
	err = j.err
	j.mu.Unlock()
	return err
}

func (j *Journal) process(batch []*request, failed error) {
	if failed != nil {
		for _, r := range batch {
			r.done <- failed
		}
		return
	}
	var buf []byte
	for _, r := range batch {
		buf = append(buf, r.data...)
	}
	if len(buf) > 0 {
		_, err := j.f.Write(buf)
		if err == nil {
			err = j.f.Sync()
		}
		if err != nil {
			err = j.fail(err)
			for _, r := range batch {
				r.done <- err
			}
			return
		}
	}
	j.mu.Lock()
	n := 0
	for _, r := range batch {
		switch {
		case r.compact:
		case r.entry != nil:
			j.pending = append(j.pending, *r.entry)
			j.durable = max(j.durable, r.entry.Seq)
			n++
		default:
			if r.ack > j.acked {
				j.acked = r.ack
				i := sort.Search(len(j.pending), func(i int) bool { return j.pending[i].Seq > j.acked })
				j.pending = append([]Entry(nil), j.pending[i:]...)
			}
			n++
		}
	}
	j.size += int64(len(buf))
	j.records += n
	dead := j.records - len(j.pending)
	j.mu.Unlock()

	explicit := false
	for _, r := range batch {
		if !r.compact {
			r.done <- nil
		}
	}
	for _, r := range batch {
		if r.compact {
			explicit = true
			r.done <- j.compact()
		}
	}
	if explicit {
		return
	}
	if (j.size > j.compactSize && j.size > 2*j.baseSize) || (dead >= j.deadMax && dead > len(j.pending)) {
		if j.compact() != nil {
			j.baseSize = j.size // do not retry on every batch
		}
	}
}

type changeKey struct {
	op        Op
	path, old string
	dir       bool
}

// coalesce keeps, for each distinct change, only the entry with the highest
// seq. Seq numbers are never changed.
func coalesce(in []Entry) []Entry {
	seen := make(map[changeKey]bool, len(in))
	out := make([]Entry, 0, len(in))
	for i := len(in) - 1; i >= 0; i-- {
		e := in[i]
		k := changeKey{e.Op, e.Path, e.OldPath, e.IsDir}
		if !seen[k] {
			seen[k] = true
			out = append(out, e)
		}
	}
	for a, b := 0, len(out)-1; a < b; a, b = a+1, b-1 {
		out[a], out[b] = out[b], out[a]
	}
	return out
}

// compact runs on the writer goroutine. It writes base + coalesced pending to
// <path>.tmp, fsyncs, renames over the journal and fsyncs the directory. The
// new file is locked before the rename so the lock is never absent.
func (j *Journal) compact() error {
	j.mu.Lock()
	if j.err != nil {
		err := j.err
		j.mu.Unlock()
		return err
	}
	keep := coalesce(j.pending)
	base := j.acked
	j.mu.Unlock()

	var buf bytes.Buffer
	line, err := encodeLine(struct {
		Base uint64 `json:"base"`
	}{base})
	if err != nil {
		return err
	}
	buf.Write(line)
	for _, e := range keep {
		if line, err = entryLine(e); err != nil {
			return err
		}
		buf.Write(line)
	}

	tmp := j.path + ".tmp"
	nf, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("journal: compact: %w", err)
	}
	abort := func(err error) error {
		nf.Close()
		os.Remove(tmp)
		return fmt.Errorf("journal: compact: %w", err)
	}
	if err := lockFile(nf); err != nil {
		return abort(err)
	}
	if _, err := nf.Write(buf.Bytes()); err != nil {
		return abort(err)
	}
	if err := nf.Sync(); err != nil {
		return abort(err)
	}
	if err := fsutil.Replace(tmp, j.path); err != nil {
		return abort(err)
	}
	old := j.f
	j.f = nf
	old.Close()
	j.size = int64(buf.Len())
	j.baseSize = j.size
	j.records = 1 + len(keep)
	j.mu.Lock()
	j.pending = keep
	j.mu.Unlock()
	if err := syncDir(filepath.Dir(j.path)); err != nil {
		return j.fail(err)
	}
	return nil
}
