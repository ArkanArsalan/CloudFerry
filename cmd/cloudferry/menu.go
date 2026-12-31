package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// The file manager's menu that lists the synced folders (Windows).

const menuInterval = 5 * time.Second

// syncedFolders is what is synced right now, read from the pairs' state files:
// nothing of a pair that is not linked or is signed out. A paused pair counts.
func syncedFolders(s *setup, pairs []config.Pair) ([]platform.SyncedFolder, error) {
	var out []platform.SyncedFolder
	for _, p := range pairs {
		pp := s.paths(p.Name)
		st, err := readState(pp.State)
		if err != nil {
			return nil, err
		}
		if !st.Linked || st.SignedOut {
			continue
		}
		us, err := units.Store{Dir: pp.WorkDir}.Load()
		if err != nil {
			return nil, err
		}
		if us.Mode != units.ModeUnits {
			us = units.State{}
		}
		whole := platform.SyncedFolder{Path: p.Local}
		var homes []platform.SyncedFolder
		for _, u := range us.Units {
			switch {
			case u.Home != "" && u.On:
				homes = append(homes, platform.SyncedFolder{Path: u.Home})
			case u.Home == "" && !u.On:
				whole.Except = append(whole.Except, filepath.Join(p.Local, u.Folder))
			}
		}
		switch {
		case !p.HomeMode:
			out = append(append(out, whole), homes...)
		case us.Root.On && us.Root.Linked: // the files directly in the home folder
			out = append(append(out, homes...), platform.SyncedFolder{Path: p.Local, FilesOnly: true})
		default:
			out = append(out, homes...)
		}
	}
	return out, nil
}

// menuKeeper writes the menu at the start and when the synced folders change.
type menuKeeper struct {
	menu    platform.FolderMenu
	folders func() ([]platform.SyncedFolder, error)
	log     *slog.Logger

	written bool
	last    []platform.SyncedFolder
	problem string // logged once
}

func (m *menuKeeper) update() {
	folders, err := m.folders()
	if err == nil && m.written && reflect.DeepEqual(folders, m.last) {
		return
	}
	if err == nil {
		_, err = m.menu.Sync(folders)
	}
	if err != nil {
		if m.problem != err.Error() {
			m.problem = err.Error()
			m.log.Warn("cannot update the file manager's menu", "error", m.problem)
		}
		m.written = false
		return
	}
	m.written, m.last, m.problem = true, folders, ""
}

func (m *menuKeeper) run(ctx context.Context) {
	tick := time.NewTicker(menuInterval)
	defer tick.Stop()
	for {
		m.update()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// folderMenu is this platform's menu that the daemon keeps current, nil where
// the file manager's extension asks the daemon itself. A variable for the tests.
var folderMenu = func() platform.FolderMenu {
	fm, err := platform.Current().FileManager()
	if err != nil {
		return nil
	}
	m, _ := fm.(platform.FolderMenu)
	return m
}
