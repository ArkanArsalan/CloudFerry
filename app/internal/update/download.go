package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	damaged        = "The download is damaged. Try again."
	downloadFailed = "The download failed. Check your internet connection and try again."
	cannotSave     = "Could not save the download. Check the free disk space and try again."
)

const dirPrefix = "update-"

var errTooLarge = errors.New("larger than allowed")

// downloadDir makes a new folder that only the user can open.
func (u *Updater) downloadDir() (string, error) {
	if err := os.MkdirAll(u.o.CacheDir, 0o700); err != nil {
		return "", err
	}
	u.removeOldDownloads()
	return os.MkdirTemp(u.o.CacheDir, dirPrefix+"*")
}

// removeOldDownloads removes what an app left that was closed during an
// update. Only one app runs at a time, so none of it is in use by another.
func (u *Updater) removeOldDownloads() {
	for _, dir := range u.oldDownloads() {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("remove old downloads: %v", err)
		}
	}
}

// oldDownloads lists the download folders in CacheDir.
func (u *Updater) oldDownloads() []string {
	entries, err := os.ReadDir(u.o.CacheDir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("remove old downloads: %v", err)
		}
		return nil
	}
	var dirs []string
	for _, e := range entries {
		// IsDir is false for a link: nothing outside CacheDir is touched.
		if e.IsDir() && strings.HasPrefix(e.Name(), dirPrefix) {
			dirs = append(dirs, filepath.Join(u.o.CacheDir, e.Name()))
		}
	}
	return dirs
}

// download saves the release file in dir and checks it against SHA256SUMS. It
// returns the file and its checksum.
func (u *Updater) download(ctx context.Context, rel Release, dir string) (path, sum string, err error) {
	sum, err = u.checksum(ctx, rel)
	if err != nil {
		return "", "", err
	}
	limit := u.maxFile
	if rel.Size > limit {
		return "", "", failure{damaged, errTooLarge}
	}
	if rel.Size > 0 {
		limit = rel.Size
	}
	path = filepath.Join(dir, rel.FileName)
	if err := u.save(ctx, rel.FileURL, path, limit); err != nil {
		return "", "", err
	}
	return path, sum, verify(path, sum)
}

// verify checks the closed file: what counts is what is on the disk.
func verify(path, sum string) error {
	got, err := hashFile(path)
	if err != nil {
		return failure{damaged, err}
	}
	if !strings.EqualFold(got, sum) {
		return failure{damaged, fmt.Errorf("checksum is %s, want %s", got, sum)}
	}
	return nil
}

// checksum returns the SHA-256 that the release gives for its file.
func (u *Updater) checksum(ctx context.Context, rel Release) (string, error) {
	var sums strings.Builder
	if err := u.get(ctx, rel.SumsURL, &sums, maxAnswer); err != nil {
		return "", err
	}
	for line := range strings.Lines(sums.String()) {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == rel.FileName { // "*" marks binary mode
			return f[0], nil
		}
	}
	return "", failure{damaged, fmt.Errorf("%s is not in %s", rel.FileName, sumsName)}
}

func (u *Updater) save(ctx context.Context, url, path string, limit int64) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return failure{cannotSave, err}
	}
	defer f.Close() // for the error paths; closed below otherwise
	if err := u.get(ctx, url, io.MultiWriter(f, &progress{u: u}), limit); err != nil {
		return err
	}
	// Whatever the umask: apt reads the file as another user.
	if err := f.Chmod(0o644); err != nil {
		return failure{cannotSave, err}
	}
	if err := f.Close(); err != nil {
		return failure{cannotSave, err}
	}
	return nil
}

// get writes the file at url into w. It fails when no data arrives for u.stall;
// there is no limit on the total time.
func (u *Updater) get(ctx context.Context, url string, w io.Writer, limit int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(u.stall, func() { cancel(fmt.Errorf("no data for %s", u.stall)) })
	defer idle.Stop()
	failed := func(err error) error {
		var disk *fs.PathError
		switch {
		case errors.As(err, &disk):
			return failure{cannotSave, err}
		case context.Cause(ctx) != nil:
			err = context.Cause(ctx)
		}
		return failure{downloadFailed, fmt.Errorf("%s: %w", url, err)}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return failed(err)
	}
	req.Header.Set("User-Agent", "CloudFerry")
	client := httpsRedirects(u.o.Client)
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		return failed(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return failed(fmt.Errorf("server answered %s", resp.Status))
	}
	body := readerFunc(func(p []byte) (int, error) {
		n, err := resp.Body.Read(p)
		if n > 0 {
			idle.Reset(u.stall)
		}
		return n, err
	})
	n, err := io.Copy(w, io.LimitReader(body, limit+1))
	if err != nil {
		return failed(err)
	}
	if n > limit {
		return failure{damaged, fmt.Errorf("%s: %w", url, errTooLarge)}
	}
	return nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// progress counts the downloaded bytes and reports each new percent.
type progress struct {
	u             *Updater
	done, percent int64
}

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	p.u.mu.Lock()
	if percent := p.done * 100 / max(p.u.state.Total, 1); percent != p.percent {
		p.percent = percent
		p.u.state.Done = p.done
		p.u.publish()
	} else {
		p.u.mu.Unlock()
	}
	return len(b), nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
