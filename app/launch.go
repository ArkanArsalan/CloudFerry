package main

import (
	"net/url"
	"path/filepath"
	"strings"
)

// EventNavigate tells the frontend to switch view (data: Launch).
const EventNavigate = "cloudferry:navigate"

// Launch is what a command line asks the window to show.
type Launch struct {
	View string `json:"view"`           // "" means no request
	Path string `json:"path,omitempty"` // absolute path of a file to highlight
}

// views the command line may ask for.
// "update" is the tray's update item, "updated" the start after an update.
var launchViews = map[string]bool{"conflicts": true, "signin": true, "update": true, "updated": true}

// parseLaunch reads `--view <name> [--path <abs>]` (also `--view=name`) from
// args, which start with the program name. Anything unknown is ignored, an
// unknown view drops the whole request, and a relative --path is dropped.
func parseLaunch(args []string) Launch {
	var view, path string
	for i := 1; i < len(args); i++ {
		name, val, hasVal := strings.Cut(args[i], "=")
		if name != "--view" && name != "--path" {
			continue
		}
		if !hasVal {
			if i+1 >= len(args) {
				break
			}
			i++
			val = args[i]
		}
		if name == "--view" {
			view = val
		} else {
			path = val
		}
	}
	if !launchViews[view] {
		return Launch{}
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		path = ""
	} else {
		path = filepath.Clean(path)
	}
	return Launch{View: view, Path: path}
}

// background is true when the app was started at login (`--background`): the
// window stays hidden and only the tray icon shows.
func background(args []string) bool {
	for i := 1; i < len(args); i++ {
		if args[i] == "--background" {
			return true
		}
	}
	return false
}

// showSecond is true when a second launch should bring the window up: any launch
// that is not a background start, or one that asks for a view.
func showSecond(args []string) bool {
	return !background(args) || parseLaunch(args).View != ""
}

// startURL is the window URL for the first instance; the frontend reads the query.
func startURL(l Launch) string {
	if l.View == "" {
		return "/"
	}
	q := url.Values{"view": {l.View}}
	if l.Path != "" {
		q.Set("path", l.Path)
	}
	return "/?" + q.Encode()
}
