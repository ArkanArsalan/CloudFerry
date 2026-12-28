package main

// Google Docs, Sheets and Slides in the Cloud tab (FR-46), and Google Drive's
// same-name items. The remote skips the documents (skip_gdocs), so sync and the
// rclone calls that change or copy something do not see them. Only the listings
// of the Cloud tab ask for them: they are links, and their names are taken.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

const googleDocMsg = "Google Docs, Sheets and Slides stay in Google Drive; open them there."

var (
	errGoogleDoc = fmt.Errorf("%w: %s", api.ErrProtected, googleDocMsg)
	errSameName  = conflictErr("two items here have the same name; open Google Drive and rename one first.")
)

// docListArgs makes a listing of the pair show the Google documents.
func docListArgs(provider string) []string {
	if provider != "gdrive" {
		return nil
	}
	return []string{"--drive-skip-gdocs=false"}
}

// isGoogleDoc recognizes a document in such a listing: it has no size.
func isGoogleDoc(provider string, e rclonecmd.Entry) bool {
	return provider == "gdrive" && !e.IsDir && e.Size == -1
}

// shownName is the name the app shows and sends back: e's own, for a Google
// document without the extension rclone adds for exporting it.
func shownName(provider string, e rclonecmd.Entry) string {
	if isGoogleDoc(provider, e) {
		for _, ext := range []string{".docx", ".xlsx", ".pptx", ".svg"} {
			if stem, ok := strings.CutSuffix(e.Name, ext); ok && stem != "" {
				return stem
			}
		}
	}
	return e.Name
}

// findEntry is the entry that an action on rel means, out of the listing of its
// folder. A Google document is refused, and so is a name that two items hold:
// rclone would pick one of them. With folder, only a folder is meant.
func findEntry(provider string, ents []rclonecmd.Entry, rel string, folder bool) (rclonecmd.Entry, error) {
	_, name := splitCloud(rel)
	var found []rclonecmd.Entry
	for _, e := range ents {
		if shownName(provider, e) == name {
			found = append(found, e)
		}
	}
	if folder && slices.ContainsFunc(found, func(e rclonecmd.Entry) bool { return e.IsDir }) {
		found = slices.DeleteFunc(found, func(e rclonecmd.Entry) bool { return !e.IsDir })
	}
	switch {
	case len(found) == 0:
		return rclonecmd.Entry{}, fmt.Errorf("%w: %q does not exist in %s any more", api.ErrNotFound, rel, cloudName(provider))
	case provider == "gdrive" && len(found) > 1:
		return rclonecmd.Entry{}, errSameName
	}
	e := found[len(found)-1]
	if isGoogleDoc(provider, e) {
		return rclonecmd.Entry{}, errGoogleDoc
	}
	return e, nil
}

// takenNames are the folded names in a folder; true marks a name that only a
// Google document holds.
type takenNames map[string]bool

// takenBy are the names that ents hold. A document holds its shown and its
// listed name.
func takenBy(provider string, ents []rclonecmd.Entry) takenNames {
	taken := takenNames{}
	for _, e := range ents {
		if !isGoogleDoc(provider, e) {
			taken[foldName(e.Name)] = false
			continue
		}
		for _, n := range []string{e.Name, shownName(provider, e)} {
			if _, used := taken[foldName(n)]; !used {
				taken[foldName(n)] = true
			}
		}
	}
	return taken
}

// takenErr refuses the name; doc says that a Google document holds it.
func takenErr(name string, doc bool) error {
	if doc {
		return fmt.Errorf("%w: %q: %s", api.ErrExists, name, googleDocMsg)
	}
	return fmt.Errorf("%w: %q already exists there", api.ErrExists, name)
}

// checkNoDocNamed refuses to give the cloud folder a name a Google document
// holds: the other listings of the cloud folder do not see documents.
func (a *app) checkNoDocNamed(ctx context.Context, p config.Pair, rel string) error {
	if p.Provider != "gdrive" {
		return nil
	}
	parent, name := splitCloud(rel)
	ents, err := a.runner.ListEntries(ctx, p.Remote+":"+parent, docListArgs(p.Provider)...)
	if errors.Is(err, rclonecmd.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot look in %s: %w", cloudName(p.Provider), err)
	}
	if takenBy(p.Provider, ents)[foldName(name)] {
		return conflictErr("a Google document is named %q in Google Drive; choose another name", name)
	}
	return nil
}
