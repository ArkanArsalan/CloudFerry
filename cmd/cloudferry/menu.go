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

// syncedFolders is what is synced right now in all pairs.
func syncedFolders(s *setup, pairs []config.Pair) ([]platform.SyncedFolder, error) {
	var out []platform.SyncedFolder
	for _, p := range pairs {
		folders, err := pairFolders(s, p)
		if err != nil {
			return nil, err
		}
		out = append(out, folders...)
	}
	return out, nil
}

// pairFolders is what is synced right now in one pair, read from its state
// files: nothing of a pair that is not linked or is signed out. A paused pair
// counts.
func pairFolders(s *setup, p config.Pair) ([]platform.SyncedFolder, error) {
	pp := s.paths(p.Name)
	st, err := readState(pp.State)
	if err != nil || !st.Linked || st.SignedOut {
		return nil, err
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
		return append([]platform.SyncedFolder{whole}, homes...), nil
	case us.Root.On && us.Root.Linked: // the files directly in the home folder
		return append(homes, platform.SyncedFolder{Path: p.Local, FilesOnly: true}), nil
	default:
		return homes, nil
	}
}

// menuKeeper writes the menu at the start and when the synced folders change.
type menuKeeper struct {
	menu  platform.FolderMenu
	pairs func() []config.Pair
	read  func(config.Pair) ([]platform.SyncedFolder, error)
	log   *slog.Logger

	written bool
	last    []platform.SyncedFolder
	problem string // of the last write; logged once

	known  map[string][]platform.SyncedFolder // by pair, as last read
	unread map[string]string                  // by pair, why it cannot be read; logged once
}

// folders is what is synced now. A pair that cannot be read keeps what it had,
// so that it never holds up the others.
func (m *menuKeeper) folders() []platform.SyncedFolder {
	if m.known == nil {
		m.known, m.unread = map[string][]platform.SyncedFolder{}, map[string]string{}
	}
	var out []platform.SyncedFolder
	for _, p := range m.pairs() {
		folders, err := m.read(p)
		if err != nil {
			if m.unread[p.Name] != err.Error() {
				m.unread[p.Name] = err.Error()
				m.log.Warn("cannot read what a pair syncs; its menu entries stay as they were", "pair", p.Name, "error", err.Error())
			}
			folders = m.known[p.Name]
		} else {
			m.known[p.Name] = folders
			delete(m.unread, p.Name)
		}
		out = append(out, folders...)
	}
	return out
}

func (m *menuKeeper) update() {
	folders := m.folders()
	if m.written && reflect.DeepEqual(folders, m.last) {
		return
	}
	if _, err := m.menu.Sync(folders); err != nil {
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
