package main

import (
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

func TestCloudScopeLocksAndLocalPaths(t *testing.T) {
	s := cloudScope{d: &pairDaemon{}, p: config.Pair{Local: "/h", HomeMode: true, RemotePath: "Work/Link"},
		st: units.State{Mode: units.ModeUnits, Units: []units.Unit{
			{Folder: "Docs", On: true, Linked: true, Home: "/h/Documents"}, {Folder: "Off", Home: "/h/Off"}}}}
	for _, c := range []struct {
		rel   string
		isDir bool
		want  string
	}{
		{"Work", true, api.LockedCloudFolder}, {"work/LINK", true, api.LockedCloudFolder},
		{"Work/Link/docs", true, api.LockedSyncedFolder}, {"Work/Link/Docs/x", true, ""},
		{"Work/Link/Docs", false, ""}, {"Work/Link/Off", true, ""}, {"Work/Other", true, ""},
		{"Work/.CloudFerry-marker", false, api.LockedMarker},
	} {
		if got := s.locked(c.rel, c.isDir); got != c.want {
			t.Errorf("locked(%q, %v) = %q, want %q", c.rel, c.isDir, got, c.want)
		}
	}
	for rel, want := range map[string]string{"Work/Link/Docs/a/b": filepath.FromSlash("/h/Documents/a/b"), "Work/Link/Off/a": "",
		"Work/Link/Docs/x.tmp": "", "Work/a": "", "Work/Link/a": ""} {
		if got, _ := s.localPath(rel, false); got != want {
			t.Errorf("localPath(%q) = %q, want %q", rel, got, want)
		}
	}
	for rel, want := range map[string]bool{"": true, "Work": true, "Work/Link/a": true, "Work/Linked": false, "Other": false} {
		if got := s.touches(rel); got != want {
			t.Errorf("touches(%q) = %v", rel, got)
		}
	}
}
