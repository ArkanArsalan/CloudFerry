package rclonecmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// MarkerName is the access-check file that must exist on both sides.
const MarkerName = ".cloudferry-marker"

// WriteFilters writes the rclone filters file: for each ignore pattern p, in
// order, the lines "- p" and "- p/**" (on Windows also for systemIgnores), after
// a first line "+ .cloudferry-marker" (without it an ignore pattern like
// ".cloudferry-*" hides the access-check marker and every run fails). The write
// is atomic and happens only if the content differs: bisync keeps an md5 of
// this file in its workdir, and the .md5 file next to it is state that is never
// touched here.
func WriteFilters(path string, ignore []string) error {
	content, err := FiltersContent(ignore)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, content) {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeFileAtomic(path, content)
}

// FiltersContent returns the exact content WriteFilters writes for ignore, or
// an error if a pattern is invalid. Nothing is written.
func FiltersContent(ignore []string) ([]byte, error) {
	for _, p := range ignore { // reject everything before anything is built
		if err := checkPattern(p); err != nil {
			return nil, err
		}
	}
	var b bytes.Buffer
	// The marker must stay visible to --check-access even though the
	// built-in ignore list contains ".cloudferry-*" (first match wins).
	fmt.Fprintf(&b, "+ %s\n", MarkerName)
	for _, p := range systemIgnores {
		if !slices.Contains(ignore, p) {
			ignore = append(slices.Clip(ignore), p)
		}
	}
	for _, p := range ignore {
		fmt.Fprintf(&b, "- %s\n- %s/**\n", p, p)
	}
	return b.Bytes(), nil
}

func writeFileAtomic(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".filters-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return fsutil.Replace(tmp.Name(), path)
}

// checkPattern accepts only plain name patterns: no control characters, no
// regex braces, "**", path separators, and no leading rule character.
func checkPattern(p string) error {
	bad := p == "" || strings.ContainsAny(p, "{}/\\") || strings.Contains(p, "**") ||
		strings.ContainsAny(p[:1], "+-#! ")
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			bad = true
		}
	}
	if bad {
		return fmt.Errorf("rclonecmd: invalid ignore pattern %q", p)
	}
	return nil
}
