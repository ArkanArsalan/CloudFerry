package api

import "testing"

func TestLinkPreviewCleanAndReason(t *testing.T) {
	clean := LinkPreview{UploadCount: 3, DownloadCount: 2, Identical: 9}
	if !clean.Clean("full") || clean.Reason("full") != "" {
		t.Error("uploads, downloads and identical files must be clean")
	}
	for name, c := range map[string]struct {
		p      LinkPreview
		mode   string
		reason string
	}{
		"replaced":  {LinkPreview{ReplacedCount: 3}, "full", "3 files would be replaced by a newer version"},
		"kept":      {LinkPreview{RenameCount: 2}, "full", "2 files kept twice"},
		"size only": {LinkPreview{SizeOnly: true}, "full", "compared by size only"},
		"quick":     {LinkPreview{}, "quick", "quick check"},
	} {
		if c.p.Clean(c.mode) || c.p.Reason(c.mode) != c.reason {
			t.Errorf("%s: clean=%v reason=%q", name, c.p.Clean(c.mode), c.p.Reason(c.mode))
		}
	}
}
