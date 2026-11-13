package rclonecmd

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/bezon/cloudferry/internal/engine"
)

const (
	maxLine      = 1 << 20 // longer lines are truncated, not failed
	maxErrors    = 50
	maxListed    = 200
	maxWouldDel  = 50
	lastErrCount = 3
)

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

func itoa(n int) string { return strconv.Itoa(n) }

type logLine struct {
	Level  string `json:"level"`
	Msg    string `json:"msg"`
	Object string `json:"object"`
	Stats  *struct {
		Bytes          int64 `json:"bytes"`
		TotalBytes     int64 `json:"totalBytes"`
		Transfers      int   `json:"transfers"`
		TotalTransfers int   `json:"totalTransfers"`
		Deletes        int   `json:"deletes"`
		Transferring   []struct {
			Name string `json:"name"`
		} `json:"transferring"`
	} `json:"stats"`
}

// logState accumulates what the log says. Memory is bounded: only the first
// sequence number of each signal and capped lists are kept.
type logState struct {
	mu         sync.Mutex
	onProgress func(engine.Progress)
	seq        int
	first      [numSignals]int // 1-based sequence of first matching line, 0 = never

	copied, deleted, renamed int
	statsDeletes             int // from the latest stats line; covers moves into the backup dir
	conflicts, skipped       []string
	wouldDelete              []string // "File was deleted" lines; only reported for a delete-guard abort
	errors                   []string
	lastErrs, lastPlain      []string
	seenConflict             map[string]bool

	// Per-file transfers. dir is the direction of the copies that follow the
	// latest "Do queued copies to PathN" line.
	dir       string
	transfers []engine.Transfer
	copyOf    map[string]int // conflict original -> index in transfers
}

func newLogState(onProgress func(engine.Progress)) *logState {
	return &logState{onProgress: onProgress, seenConflict: map[string]bool{}, copyOf: map[string]int{}}
}

// readLines feeds every line of r to st. Lines longer than maxLine are cut.
func readLines(r io.Reader, st *logState) {
	br := bufio.NewReaderSize(r, 64*1024)
	var cur []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if room := maxLine - len(cur); room > 0 {
			if len(chunk) > room {
				chunk = chunk[:room]
			}
			cur = append(cur, chunk...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(cur) > 0 {
			st.add(string(cur))
			cur = cur[:0]
		}
		if err != nil {
			return
		}
	}
}

func (st *logState) add(raw string) {
	raw = strings.TrimRight(ansiRe.ReplaceAllString(raw, ""), "\r\n")
	if strings.TrimSpace(raw) == "" {
		return
	}
	var ll logLine
	if strings.HasPrefix(raw, "{") && json.Unmarshal([]byte(raw), &ll) == nil {
		// JSON line
	} else {
		ll = logLine{Msg: raw}
	}
	ll.Msg = ansiRe.ReplaceAllString(ll.Msg, "")
	level := strings.ToLower(ll.Level)

	var prog *engine.Progress
	st.mu.Lock()
	st.seq++
	low := strings.ToLower(ll.Msg)
	// Offline and auth signals must not match a file name: drop the object
	// name from the text they are matched against.
	lowNoObj := low
	if ll.Object != "" {
		lowNoObj = strings.ReplaceAll(low, strings.ToLower(ll.Object), "")
	}
	for _, p := range patterns {
		hay := low
		if p.sig == sigOffline || p.sig == sigAuth {
			hay = lowNoObj
		}
		if st.first[p.sig] != 0 || !strings.Contains(hay, p.text) {
			continue
		}
		if (p.skipInfo && level == "info") || (p.except != "" && strings.Contains(low, p.except)) {
			continue
		}
		st.first[p.sig] = st.seq
	}
	switch {
	case ll.Stats != nil:
		pr := engine.Progress{Bytes: ll.Stats.Bytes, TotalBytes: ll.Stats.TotalBytes,
			Transfers: ll.Stats.Transfers, TotalTransfers: ll.Stats.TotalTransfers}
		if len(ll.Stats.Transferring) > 0 {
			pr.CurrentFile = ll.Stats.Transferring[0].Name
		}
		prog = &pr
		st.statsDeletes = ll.Stats.Deletes
	case strings.HasPrefix(ll.Msg, "Copied ("):
		st.copied++
	case ll.Msg == "Deleted":
		st.deleted++
	case strings.Contains(low, "renaming path"):
		st.renamed++
	}
	st.noteTransfer(ll.Msg, low, ll.Object)
	if i := strings.Index(low, "new or changed in both paths"); i >= 0 {
		p := strings.TrimSpace(ll.Msg[i+len("new or changed in both paths"):])
		p = strings.TrimSpace(strings.TrimPrefix(p, "-"))
		if p == "" {
			p = ll.Object
		}
		if p != "" && !st.seenConflict[p] && len(st.conflicts) < maxListed {
			st.seenConflict[p] = true
			st.conflicts = append(st.conflicts, p)
		}
	}
	if i := strings.Index(low, "file was deleted"); i >= 0 && len(st.wouldDelete) < maxWouldDel {
		p := strings.TrimSpace(ll.Msg[i+len("file was deleted"):])
		if p = strings.TrimSpace(strings.TrimPrefix(p, "-")); p != "" {
			st.wouldDelete = append(st.wouldDelete, p)
		}
	}
	if strings.Contains(low, "can't follow symlink") || strings.Contains(low, "non-regular file") {
		s := ll.Object
		if s == "" {
			s = ll.Msg
		}
		if len(st.skipped) < maxListed {
			st.skipped = append(st.skipped, s)
		}
	}
	if level == "error" || level == "critical" {
		if len(st.errors) < maxErrors {
			st.errors = append(st.errors, ll.Msg)
		}
		st.lastErrs = pushLast(st.lastErrs, ll.Msg)
	} else if level == "notice" && (strings.Contains(low, "fatal error") || strings.Contains(low, "failed to")) {
		st.lastErrs = pushLast(st.lastErrs, ll.Msg)
	} else if level == "" {
		st.lastPlain = pushLast(st.lastPlain, ll.Msg)
	}
	cb := st.onProgress
	st.mu.Unlock()
	if prog != nil && cb != nil {
		cb(*prog)
	}
}

var conflictCopyRe = regexp.MustCompile(`\.conflict\d+`)

// noteTransfer records the per-file lines of bisync's log (shapes pinned by
// TestRealTransfers): the copy direction comes from the "Do queued copies to
// Path1|Path2" line before the copies; "Copied (...)" with an object is a
// transfer; "Moved into backup dir" is a local delete (the backup dir is the
// local trash); "Deleted" is a remote delete; "Moved (server-side) to:
// <name>.conflictN" is a conflict rename. Best effort, capped.
func (st *logState) noteTransfer(msg, low, object string) {
	switch {
	case strings.Contains(low, "do queued copies to"):
		// "- Path2 Do queued copies to - Path1": the target is named last.
		target := low[strings.Index(low, "do queued copies to"):]
		switch {
		case strings.Contains(target, "path1"):
			st.dir = engine.OpDownload
		case strings.Contains(target, "path2"):
			st.dir = engine.OpUpload
		}
		return
	case object == "":
		return
	case strings.HasPrefix(msg, "Moved (server-side) to: "):
		cp := strings.TrimSpace(strings.TrimPrefix(msg, "Moved (server-side) to: "))
		if !conflictCopyRe.MatchString(cp) {
			return
		}
		if !strings.Contains(cp, "/") { // rclone may print the name without its folder
			cp = path.Join(path.Dir(object), cp)
		}
		if _, ok := st.copyOf[object]; !ok {
			st.copyOf[object] = len(st.transfers)
			st.appendTransfer(engine.Transfer{Op: engine.OpConflict, Path: object, Copy: cp})
		}
		return
	}
	switch {
	case strings.HasPrefix(msg, "Copied (") && st.dir != "":
		st.appendTransfer(engine.Transfer{Op: st.dir, Path: object})
	case msg == "Moved into backup dir":
		st.appendTransfer(engine.Transfer{Op: engine.OpDeleteLocal, Path: object})
	case msg == "Deleted":
		st.appendTransfer(engine.Transfer{Op: engine.OpDeleteRemote, Path: object})
	}
}

func (st *logState) appendTransfer(t engine.Transfer) {
	if len(st.transfers) < engine.MaxTransfers {
		st.transfers = append(st.transfers, t)
	}
}

// result returns the transfers without the noise rclone makes around them:
// the copies of conflict files (reported as the conflict instead) and a local
// "backup" of a file that a download then overwrote (that is a download; the
// old version is in the trash). Caller holds st.mu.
func (st *logState) result() []engine.Transfer {
	downloaded := map[string]bool{}
	for _, t := range st.transfers {
		if t.Op == engine.OpDownload {
			downloaded[t.Path] = true
		}
	}
	var out []engine.Transfer
	for _, t := range st.transfers {
		switch {
		case (t.Op == engine.OpUpload || t.Op == engine.OpDownload) && conflictCopyRe.MatchString(t.Path):
		case t.Op == engine.OpDeleteLocal && downloaded[t.Path]:
		default:
			out = append(out, t)
		}
	}
	return out
}

func pushLast(s []string, m string) []string {
	if len(m) > 300 {
		m = m[:300]
	}
	s = append(s, m)
	if len(s) > lastErrCount {
		s = s[1:]
	}
	return s
}
