package main

// Edited copies of the Cloud tab (FR-45). A cloud file without a synced copy is
// opened as a writable copy "<openDir>/<pair>/<id>/<name>"; "<id>.json" beside
// the folder says what was downloaded, so edits are found again after a daemon
// restart. A copy that was changed and not uploaded is never overwritten or
// pruned. Rule: a file is disposable only if it still has the recorded hash, or
// has no record and is read-only.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

const snapshotPrefix = ".upload-"

type editRecord struct {
	Path     string    `json:"path"` // cloud path
	Remote   string    `json:"remote"`
	Provider string    `json:"provider"`
	Account  string    `json:"account"`
	Size     int64     `json:"size"`     // of the cloud file when it was downloaded; -1 = unknown
	ModTime  time.Time `json:"mod_time"` // same
	SHA256   string    `json:"sha256"`   // of the content the cloud already has
}

func (d *pairDaemon) accountNow() string {
	if d.sw == nil {
		return ""
	}
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	return d.sw.st.AccountID
}

func editRecordFor(s cloudScope, src cloudSource) editRecord {
	return editRecord{Path: src.rel, Remote: s.p.Remote, Provider: s.p.Provider, Account: s.d.accountNow(),
		Size: src.size, ModTime: src.modTime}
}

// sameCloud reports whether the copy surely came from the cloud the pair uses
// now. A pair that CloudFerry signs in must know both accounts; a configured
// remote has none.
func (r editRecord) sameCloud(s cloudScope) bool {
	now := s.d.accountNow()
	return r.Remote == s.p.Remote && r.Provider == s.p.Provider && r.Account == now &&
		(knownAccount(now) || (now == "" && !canSignIn(s.p)))
}

// recordAccount stores the account of a signed-in pair whose state does not
// name it yet (signed in before FR-44), so that copies can be uploaded back. If
// it cannot be read nothing is stored, and the upload is refused.
func (b *daemonBackend) recordAccount(ctx context.Context, s cloudScope) {
	if !canSignIn(s.p) || s.d.sw == nil || s.d.accountNow() != "" {
		return
	}
	cfgFile, rclone := b.onb.a.setup.cfg.Daemon.RcloneConfig, b.onb.a.runner.RclonePath
	crypt, err := newCrypt(rclone, cfgFile)
	if err != nil {
		return
	}
	b.onb.loginMu.Lock()
	defer b.onb.loginMu.Unlock()
	o := loginOpts{Rclone: rclone, Config: cfgFile, Remote: s.p.Remote, Crypt: crypt}
	id, err := o.configAccount(ctx, s.p.Provider)
	if err != nil || id == "" {
		return
	}
	s.d.sw.mu.Lock()
	defer s.d.sw.mu.Unlock()
	if st := &s.d.sw.st; st.AccountID == "" && !st.SignedOut && !st.Unchecked {
		st.AccountID = id
		if err := s.d.sw.write(s.d.s.Status()); err != nil {
			b.onb.log.Warn("cannot save the account of the pair", "pair", s.p.Name, "error", err.Error())
		}
	}
}

func (r editRecord) id() string {
	sum := sha256.Sum256([]byte(r.Provider + "\x00" + r.Remote + "\x00" + r.Account + "\x00" + r.Path))
	return hex.EncodeToString(sum[:8])
}

func (r editRecord) local(dir string) string { return filepath.Join(dir, path.Base(r.Path)) }

func readEdit(dir string) (editRecord, bool) {
	var r editRecord
	b, err := os.ReadFile(dir + ".json")
	if err != nil || json.Unmarshal(b, &r) != nil || r.Path == "" || api.CheckCloudPath(r.Path) != nil {
		return editRecord{}, false
	}
	return r, true
}

func writeEdit(dir string, r editRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeFileAtomic(dir+".json", b)
}

// hashFile hashes a regular file, copying it to w on the way.
func hashFile(p string, w io.Writer) (string, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", p)
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(h, w), f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// disposable reports whether removing p loses nothing; rec is nil for a file
// without a record. Anything that cannot be told is not disposable.
func disposable(p string, rec *editRecord) bool {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	if rec == nil {
		return fi.Mode().Perm()&0o222 == 0
	}
	sum, err := hashFile(p, io.Discard)
	return err == nil && sum == rec.SHA256
}

func (b *daemonBackend) keepsCopy(dir, file string) bool {
	b.editMu.Lock()
	defer b.editMu.Unlock()
	if rec, ok := readEdit(dir); ok {
		return !disposable(file, &rec)
	}
	return !disposable(file, nil)
}

// replaceCopy is fsutil.ReplaceReadOnly; tests make it fail.
var replaceCopy = fsutil.ReplaceReadOnly

var errCopyChanged = errors.New("the copy changed")

// hashCopy hashes a copy without a record; tests change the copy first.
var hashCopy = func(p string) (string, error) { return hashFile(p, io.Discard) }

// changedCopy is what installCopy returns for a copy that is not disposable:
// nil, for the changes it holds are kept, or why it cannot be read. A folder or
// a link at the path of the copy is an error too.
func changedCopy(final string) error {
	_, err := hashFile(final, io.Discard)
	return err
}

// installCopy puts the downloaded part in place as a tracked, writable copy,
// unless the copy there holds changes. The new file stays read-only until its
// record is written, so a crash never leaves a writable file with a wrong one.
// The old record stays until the new file is there: an editor that has the copy
// open may still save to it, and without a record a read-only copy counts as
// disposable.
func (b *daemonBackend) installCopy(part, dir, final string, rec editRecord) error {
	sum, err := hashFile(part, io.Discard)
	if err != nil {
		return err
	}
	rec.SHA256 = sum
	if err := os.Chmod(part, 0o400); err != nil {
		return err
	}
	b.editMu.Lock()
	defer b.editMu.Unlock()
	var old *editRecord
	if r, ok := readEdit(dir); ok {
		old = &r
	}
	if !disposable(final, old) {
		return changedCopy(final) // changed while we downloaded
	}
	seen, release, err := holdCopy(final, old)
	if errors.Is(err, errCopyChanged) {
		return nil
	}
	if err != nil {
		return err
	}
	// A save between a check and its rename, through a handle opened before
	// holdCopy or by renaming a file over the copy, cannot be seen.
	err = replaceCopy(part, final, func() error {
		if disposable(final, seen) {
			return nil
		}
		if err := changedCopy(final); err != nil {
			return err
		}
		return errCopyChanged
	})
	if errors.Is(err, errCopyChanged) {
		return release() // saved while we waited for the file: keep that
	}
	if err != nil {
		return errors.Join(err, release())
	}
	if err := writeEdit(dir, rec); err != nil {
		// With the old record the new copy would pass for an edited one.
		return errors.Join(err, os.Remove(dir+".json"))
	}
	return os.Chmod(final, 0o600)
}

// holdCopy makes the disposable copy at final read-only, so that nothing opens
// it for writing while it is replaced. seen is what disposable must still agree
// with just before the rename. release is for a copy that was not replaced: it
// makes it writable again if it has a record or has changed (a read-only file
// without a record counts as disposable), and otherwise restores its mode.
func holdCopy(final string, old *editRecord) (seen *editRecord, release func() error, err error) {
	fi, err := os.Lstat(final)
	if errors.Is(err, fs.ErrNotExist) {
		return old, func() error { return nil }, nil
	}
	if err != nil {
		return nil, nil, err
	}
	seen = old
	if seen == nil {
		sum, err := hashCopy(final)
		if err != nil {
			return nil, nil, err
		}
		// Read-only after the hash too, or an edit made meanwhile would be
		// taken for what the copy held before.
		if !disposable(final, nil) {
			return nil, nil, errCopyChanged
		}
		seen = &editRecord{SHA256: sum}
	}
	if err := os.Chmod(final, 0o400); err != nil {
		return nil, nil, err
	}
	release = func() error {
		mode := fi.Mode().Perm()
		if old != nil || !disposable(final, seen) {
			mode = 0o600
		}
		if err := os.Chmod(final, mode); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return seen, release, nil
}

// pruneOpenCache removes opened copies older than a week, now and daily.
func (b *daemonBackend) pruneOpenCache(ctx context.Context) {
	if b.openDir == "" {
		return
	}
	tick := time.NewTicker(24 * time.Hour)
	defer tick.Stop()
	for {
		b.pruneCopies()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (b *daemonBackend) pruneCopies() {
	b.editMu.Lock()
	defer b.editMu.Unlock()
	dirs, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(b.openDir), "*", "*"))
	for _, dir := range dirs {
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || time.Since(fi.ModTime()) <= openKeepFor {
			continue
		}
		rec, tracked := readEdit(dir)
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		// Anything else in the folder may be the user's work ("Save as").
		keep := slices.ContainsFunc(ents, func(e fs.DirEntry) bool {
			p := filepath.Join(dir, e.Name())
			if tracked && p == rec.local(dir) {
				return !disposable(p, &rec)
			}
			return !strings.HasSuffix(e.Name(), ".part") && !disposable(p, nil)
		})
		if !keep && os.RemoveAll(dir) == nil {
			_ = os.Remove(dir + ".json")
		}
	}
}

// removeUploadSnapshots removes what an upload of a stopped daemon left.
func removeUploadSnapshots(openDir string) {
	if openDir == "" {
		return
	}
	old, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(openDir), snapshotPrefix+"*"))
	for _, p := range old {
		_ = os.RemoveAll(p)
	}
}

// editDir is the folder of one tracked copy; id comes from the client.
func (b *daemonBackend) editDir(pair, id string) (string, editRecord, error) {
	missing := fmt.Errorf("%w: there is no edited copy %q", api.ErrNotFound, id)
	if raw, err := hex.DecodeString(id); err != nil || len(raw) != 8 || b.openDir == "" {
		return "", editRecord{}, missing
	}
	dir := filepath.Join(b.openDir, pair, id)
	rec, ok := readEdit(dir)
	if !ok {
		return "", editRecord{}, missing
	}
	return dir, rec, nil
}

// cloudHas looks for the cloud file of rec; same is true if it did not change.
func cloudHas(ents []rclonecmd.Entry, rec editRecord) (same bool) {
	_, name := splitCloud(rec.Path)
	return slices.ContainsFunc(ents, func(e rclonecmd.Entry) bool {
		return e.Name == name && !e.IsDir && !isGoogleDoc(rec.Provider, e) && e.Size == rec.Size && e.ModTime.Equal(rec.ModTime)
	})
}

// CloudEdits lists the tracked copies. It also works signed out and offline: a
// changed copy is then "modified" even if the cloud file changed too.
func (b *daemonBackend) CloudEdits(ctx context.Context, name string) (_ []api.CloudEdit, err error) {
	defer b.signInResult(name, &err)
	d, err := b.lookup(name)
	if err != nil {
		return nil, err
	}
	out, recs := []api.CloudEdit{}, []editRecord{}
	if b.openDir == "" {
		return out, nil
	}
	b.editMu.Lock()
	files, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(b.openDir), d.pair.Name, "*.json"))
	for _, f := range files {
		dir := strings.TrimSuffix(f, ".json")
		rec, ok := readEdit(dir)
		if !ok {
			continue
		}
		if fi, err := os.Lstat(rec.local(dir)); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		state := api.EditUnchanged
		if !disposable(rec.local(dir), &rec) {
			state = api.EditModified
		}
		out = append(out, api.CloudEdit{ID: filepath.Base(dir), Path: rec.Path, Local: rec.local(dir), State: state})
		recs = append(recs, rec)
	}
	b.editMu.Unlock()
	if s, err := b.cloudAccess(name); err == nil {
		listed := map[string][]rclonecmd.Entry{}
		for i := range out {
			if out[i].State != api.EditModified || !recs[i].sameCloud(s) {
				continue
			}
			dir, _ := splitCloud(recs[i].Path)
			ents, ok := listed[dir]
			if !ok {
				var err error
				if ents, err = b.cloudEntries(ctx, s, dir); err != nil && !errors.Is(err, api.ErrNotFound) {
					continue // unknown; the upload looks again
				}
				listed[dir] = ents
			}
			if !cloudHas(ents, recs[i]) {
				out[i].State = api.EditConflict
			}
		}
	}
	slices.SortFunc(out, func(a, c api.CloudEdit) int { return strings.Compare(a.Path, c.Path) })
	return out, nil
}

// CloudDiscardEdit removes a tracked copy and its changes, at the user's request.
func (b *daemonBackend) CloudDiscardEdit(name, id string) error {
	d, err := b.lookup(name)
	if err != nil {
		return err
	}
	b.editMu.Lock()
	defer b.editMu.Unlock()
	dir, rec, err := b.editDir(d.pair.Name, id)
	if err != nil {
		return err
	}
	if err := os.Remove(rec.local(dir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(dir + ".json"); err != nil {
		return err
	}
	_ = os.Remove(dir) // stays if the user saved something else there
	return nil
}

// editToUpload checks that the copy may go back to the cloud the pair uses now.
func (b *daemonBackend) editToUpload(name, id string) (cloudScope, string, editRecord, error) {
	s, err := b.cloudAccess(name)
	if err != nil {
		return s, "", editRecord{}, err
	}
	dir, rec, err := b.editDir(s.p.Name, id)
	switch {
	case err != nil:
	case !rec.sameCloud(s):
		err = conflictErr("this copy may be from another account or cloud, so it is not uploaded; sign in with the one it was opened from, or upload the file yourself")
	case s.locked(rec.Path, false) == api.LockedMarker:
		err = protectedErr(rec.Path, api.LockedMarker)
	default:
		if fi, serr := os.Lstat(rec.local(dir)); serr != nil || !fi.Mode().IsRegular() {
			err = fmt.Errorf("%w: the edited copy of %q is not there any more", api.ErrNotFound, rec.Path)
		}
	}
	return s, dir, rec, err
}

// CloudUploadEdit queues the upload of a changed copy.
func (b *daemonBackend) CloudUploadEdit(_ context.Context, name, id string) (api.CloudJob, error) {
	s, _, _, err := b.editToUpload(name, id)
	if err != nil {
		return api.CloudJob{}, err
	}
	return b.addJob(s.d, api.JobUpload, nil, func(r *jobRun) error {
		s, dir, rec, err := b.editToUpload(name, id)
		if err != nil {
			return err
		}
		// It may replace a file of a synced area: never during a sync (I5).
		var uerr error
		if err := b.holdSyncs(r.j.ctx, s, []string{rec.Path}, func() {
			if s.d.sw != nil {
				if uerr = s.d.cloudChangeErr(); uerr != nil {
					return
				}
			}
			uerr = b.uploadEdit(r, s, dir, rec)
		}); err != nil {
			return err
		}
		return uerr
	})
}

// uploadEdit puts the copy back. If the cloud file changed since the download,
// it goes beside it as a conflicted copy, so neither version is lost.
func (b *daemonBackend) uploadEdit(r *jobRun, s cloudScope, dir string, rec editRecord) error {
	ctx := r.j.ctx
	if err := os.MkdirAll(b.openDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(b.openDir, snapshotPrefix+"*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	// A snapshot: what is recorded as uploaded is exactly what was sent, even if
	// the user saves again meanwhile.
	folder, base := splitCloud(rec.Path)
	snap := filepath.Join(tmp, base)
	f, err := os.OpenFile(snap, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sum, err := hashFile(rec.local(dir), f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || sum == rec.SHA256 {
		return err // nothing to upload
	}
	fi, err := os.Stat(snap)
	if err != nil {
		return err
	}
	ents, err := b.cloudEntries(ctx, s, folder)
	if err != nil && !errors.Is(err, api.ErrNotFound) {
		return err
	}
	if _, err := findEntry(s.p.Provider, ents, rec.Path, false); errors.Is(err, errSameName) {
		return err // replacing would hit whichever of the two rclone picks
	}
	target, opts := rec.Path, rclonecmd.CopyOpts{Immutable: true}
	if cloudHas(ents, rec) {
		opts = rclonecmd.CopyOpts{Replace: true}
	} else {
		taken := takenBy(s.p.Provider, ents)
		if _, used := taken[foldName(base)]; used {
			ext := path.Ext(base)
			if ext == base || len(ext) > 32 {
				ext = ""
			}
			mark := " (conflicted copy " + time.Now().Format("2006-01-02") + ")"
			// room for the " (n)" of freeName
			stem := cutName(strings.TrimSuffix(base, ext), nameMax-len(mark)-len(ext)-len(" (999)"))
			name := stem + mark + ext
			if name, err = freeName(taken, name, false, api.ConflictKeepBoth); err != nil {
				return err
			}
			target = joinCloud(folder, name)
		}
	}
	if err := api.CheckCloudPath(target); err != nil {
		return err
	}
	r.update(func(c *api.CloudJob) { c.FilesTotal, c.BytesTotal = 1, fi.Size() })
	if err := r.copy(snap, s.p.Remote+":"+target, opts, 1, fi.Size()); err != nil {
		return err
	}
	r.addResult(target)

	rec.SHA256 = sum
	if target == rec.Path {
		rec.Size = -1 // if it cannot be read back, the next upload is a conflicted copy
		if ents, err := b.cloudEntries(ctx, s, folder); err == nil {
			for _, e := range ents {
				if e.Name == base && !e.IsDir && !isGoogleDoc(rec.Provider, e) {
					rec.Size, rec.ModTime = e.Size, e.ModTime
				}
			}
		}
	}
	b.editMu.Lock()
	defer b.editMu.Unlock()
	if _, ok := readEdit(dir); !ok {
		return nil // discarded meanwhile
	}
	return writeEdit(dir, rec)
}
