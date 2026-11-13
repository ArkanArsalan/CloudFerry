package rclonecmd

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	maxLine      = 1 << 20 // longer lines are truncated, not failed
	maxErrors    = 50
	maxListed    = 200
	maxWouldDel  = 50
	lastErrCount = 3
)

// Progress is a best-effort snapshot from an rclone stats line.
type Progress struct {
	Bytes, TotalBytes         int64
	Transfers, TotalTransfers int
	CurrentFile               string
}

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
	onProgress func(Progress)
	seq        int
	first      [numSignals]int // 1-based sequence of first matching line, 0 = never

	copied, deleted, renamed int
	statsDeletes             int // from the latest stats line; covers moves into the backup dir
	conflicts, skipped       []string
	wouldDelete              []string // "File was deleted" lines; only reported for a delete-guard abort
	errors                   []string
	lastErrs, lastPlain      []string
	seenConflict             map[string]bool
}

func newLogState(onProgress func(Progress)) *logState {
	return &logState{onProgress: onProgress, seenConflict: map[string]bool{}}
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

	var prog *Progress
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
		pr := Progress{Bytes: ll.Stats.Bytes, TotalBytes: ll.Stats.TotalBytes,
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
