// Package history is the daemon's activity log (FR-37): transfers, conflicts,
// errors and one summary per completed sync, in one SQLite file that only the
// daemon opens. Live progress is never stored here. A missing or corrupt file
// never stops syncing: it is created, or set aside and recreated.
package history

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	_ "modernc.org/sqlite" // pure-Go SQLite driver (D-013: no cgo)
)

// Retention is how long entries are kept (FR-37d).
const Retention = 90 * 24 * time.Hour

// Query limits.
const (
	DefaultLimit = 50
	MaxLimit     = 500
)

// Kinds of entry.
const (
	KindTransfer = "transfer"
	KindConflict = "conflict"
	KindError    = "error"
	KindSync     = "sync"
)

// timeLayout is fixed width and UTC, so that text order is time order.
const timeLayout = "2006-01-02T15:04:05.000Z"

// Entry and Filter are the API types (docs/API.md); see package api.
type (
	Entry  = api.HistoryEntry
	Filter = api.HistoryFilter
)

// DB is an open history database. Safe for concurrent use.
type DB struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS entries (
	id INTEGER PRIMARY KEY, time TEXT NOT NULL, pair TEXT NOT NULL, kind TEXT NOT NULL,
	op TEXT NOT NULL, path TEXT NOT NULL, message TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS entries_pair_id ON entries(pair, id);
CREATE INDEX IF NOT EXISTS entries_time ON entries(time);`

// Open opens or creates the database at path (directory 0700 if missing). A
// file that is not a usable database is renamed to <path>.corrupt-<timestamp>
// and a new one is created; log (may be nil) is told.
func Open(path string, log *slog.Logger) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	d, err := openChecked(path)
	if err == nil {
		return d, nil
	}
	if _, serr := os.Lstat(path); serr != nil {
		return nil, err // not a corrupt file: for example a directory that cannot be written
	}
	aside := path + ".corrupt-" + time.Now().UTC().Format("20060102T150405Z")
	if rerr := os.Rename(path, aside); rerr != nil {
		return nil, fmt.Errorf("history file %s is unusable (%v) and cannot be set aside: %w", path, err, rerr)
	}
	for _, ext := range []string{"-wal", "-shm"} {
		_ = os.Rename(path+ext, aside+ext)
	}
	if log != nil {
		log.Warn("the history file was unusable and was set aside; starting a new one", "file", aside, "problem", err.Error())
	}
	return openChecked(path)
}

// openChecked opens path and verifies the schema and file integrity.
func openChecked(path string) (*DB, error) {
	q := url.Values{}
	for _, p := range []string{"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)"} {
		q.Add("_pragma", p)
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0o600); err == nil { // private from the start; sqlite gives -wal/-shm the same mode
		f.Close()
	}
	p := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p // "file://C:..." would name a host called "C:..."
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: q.Encode()}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; the daemon's load is tiny
	fail := func(err error) (*DB, error) { db.Close(); return nil, err }
	var check string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil {
		return fail(err)
	}
	if check != "ok" {
		return fail(errors.New("integrity check failed: " + check))
	}
	if _, err := db.Exec(schema); err != nil {
		return fail(err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM (SELECT id, time, pair, kind, op, path, message FROM entries LIMIT 1)").Scan(&n); err != nil {
		return fail(err)
	}
	for _, ext := range []string{"", "-wal", "-shm"} { // the history lists file names: private (an older file may be 0644)
		_ = os.Chmod(path+ext, 0o600)
	}
	return &DB{db}, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.db.Close() }

// Add stores entries in one transaction. ID is assigned; a zero Time is now.
func (d *DB) Add(entries ...Entry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.Prepare("INSERT INTO entries(time, pair, kind, op, path, message) VALUES (?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer st.Close()
	for _, e := range entries {
		if e.Time.IsZero() {
			e.Time = time.Now()
		}
		if _, err := st.Exec(e.Time.UTC().Format(timeLayout), e.Pair, e.Kind, e.Op, e.Path, e.Message); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Query returns entries newest first. nextBefore is the Before value for the
// next page, 0 when there is no more.
func (d *DB) Query(f Filter) (entries []Entry, nextBefore int64, err error) {
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	where, args := []string{"1=1"}, []any{}
	if f.Pair != "" {
		where, args = append(where, "pair = ?"), append(args, f.Pair)
	}
	if f.Kind != "" {
		where, args = append(where, "kind = ?"), append(args, f.Kind)
	}
	if f.Before > 0 {
		where, args = append(where, "id < ?"), append(args, f.Before)
	}
	if f.Q != "" {
		q := strings.ToLower(f.Q)
		where, args = append(where, "(instr(lower(path), ?) > 0 OR instr(lower(message), ?) > 0)"), append(args, q, q)
	}
	args = append(args, limit+1)
	rows, err := d.db.Query("SELECT id, time, pair, kind, op, path, message FROM entries WHERE "+
		strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	entries = []Entry{}
	for rows.Next() {
		var e Entry
		var ts string
		if err := rows.Scan(&e.ID, &ts, &e.Pair, &e.Kind, &e.Op, &e.Path, &e.Message); err != nil {
			return nil, 0, err
		}
		e.Time, _ = time.Parse(timeLayout, ts)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(entries) > limit {
		entries = entries[:limit]
		nextBefore = entries[limit-1].ID
	}
	return entries, nextBefore, nil
}

// Prune deletes entries older than olderThan and returns how many.
func (d *DB) Prune(olderThan time.Time) (int, error) {
	res, err := d.db.Exec("DELETE FROM entries WHERE time < ?", olderThan.UTC().Format(timeLayout))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
