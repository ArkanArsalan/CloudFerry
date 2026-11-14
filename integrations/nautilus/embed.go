// Package nautilusext embeds the Nautilus extension and its emblem icons so
// "cloudferry integration install" can write them (go:embed cannot reach
// outside the package directory).
package nautilusext

import (
	"embed"
	"io/fs"
	"path"
)

//go:embed cloudferry_nautilus.py
var script []byte

//go:embed icons/hicolor/scalable/emblems/*.svg
var iconFS embed.FS

const iconDir = "icons/hicolor/scalable/emblems"

// Script is the extension's Python source.
func Script() []byte { return script }

// Icons maps each emblem file name to its SVG content.
func Icons() map[string][]byte {
	out := map[string][]byte{}
	entries, _ := fs.ReadDir(iconFS, iconDir)
	for _, e := range entries {
		if b, err := iconFS.ReadFile(path.Join(iconDir, e.Name())); err == nil {
			out[e.Name()] = b
		}
	}
	return out
}
