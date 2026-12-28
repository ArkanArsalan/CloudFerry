package main

// Uploads and cloud-to-cloud copies of the Cloud tab (FR-45). Nothing existing
// is ever replaced: the names are checked first and rclone runs --immutable.

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

// cloudFolder checks that dir ("" = the top) is a folder that may receive entries.
func (b *daemonBackend) cloudFolder(ctx context.Context, s cloudScope, dir string) error {
	if err := api.CheckCloudPath(dir); err != nil {
		return err
	}
	if dir == "" {
		return nil
	}
	if s.locked(dir, true) == api.LockedMarker {
		return protectedErr(dir, api.LockedMarker)
	}
	parent, _ := splitCloud(dir)
	ents, err := b.cloudEntries(ctx, s, parent)
	if err != nil {
		return err
	}
	e, err := findEntry(s.p.Provider, ents, dir, true)
	if err != nil {
		return err
	}
	if !e.IsDir {
		return badRequest("%q is not a folder", dir)
	}
	return nil
}

// cloudTaken are the folded names in a cloud folder.
func (b *daemonBackend) cloudTaken(ctx context.Context, s cloudScope, dir string) (takenNames, error) {
	ents, err := b.cloudEntries(ctx, s, dir)
	if err != nil {
		return nil, err
	}
	return takenBy(s.p.Provider, ents), nil
}

// uploadSources checks files and folders of this computer.
func uploadSources(paths []string) ([]cloudSource, error) {
	if len(paths) == 0 || len(paths) > api.CloudPathsMax {
		return nil, badRequest("name between 1 and %d files or folders", api.CloudPathsMax)
	}
	var out []cloudSource
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return nil, badRequest("%q is not an absolute path", p)
		}
		p = filepath.Clean(p)
		fi, err := os.Lstat(p)
		if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) {
			return nil, badRequest("%q is not a file or folder that can be uploaded", p)
		}
		name := filepath.Base(p)
		if err := api.CheckCloudName(name); err != nil {
			return nil, err
		}
		out = append(out, cloudSource{rel: p, name: name, isDir: fi.IsDir()})
	}
	return out, nil
}

// localSize counts what rclone will upload from p: regular files, no markers.
func localSize(p string) (files int, size int64, err error) {
	err = filepath.WalkDir(p, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".cloudferry-") {
			return nil
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		files, size = files+1, size+fi.Size()
		return nil
	})
	return files, size, err
}

func (b *daemonBackend) uploadJob(ctx context.Context, s cloudScope, req api.CloudJobRequest) (api.CloudJob, error) {
	srcs, err := uploadSources(req.Paths)
	if err != nil {
		return api.CloudJob{}, err
	}
	size := func(_ context.Context, src cloudSource) (int, int64, error) { return localSize(src.rel) }
	return b.putJob(ctx, s, req, srcs, size, func(src cloudSource) string { return src.rel })
}

func (b *daemonBackend) copyJob(ctx context.Context, s cloudScope, req api.CloudJobRequest) (api.CloudJob, error) {
	srcs, err := b.cloudSources(ctx, s, req.Paths)
	if err != nil {
		return api.CloudJob{}, err
	}
	for _, src := range srcs {
		if _, inside := underCloud(src.rel, req.Dest); inside && src.isDir {
			return api.CloudJob{}, badRequest("%q cannot be copied into itself", src.rel)
		}
	}
	size := func(ctx context.Context, src cloudSource) (int, int64, error) { return b.treeSize(ctx, s, src) }
	return b.putJob(ctx, s, req, srcs, size, func(src cloudSource) string { return s.p.Remote + ":" + src.rel })
}

// putJob queues the copy of srcs (local or cloud) into the cloud folder req.Dest.
func (b *daemonBackend) putJob(ctx context.Context, s cloudScope, req api.CloudJobRequest, srcs []cloudSource,
	size func(context.Context, cloudSource) (int, int64, error), from func(cloudSource) string) (api.CloudJob, error) {
	if err := b.cloudFolder(ctx, s, req.Dest); err != nil {
		return api.CloudJob{}, err
	}
	taken, err := b.cloudTaken(ctx, s, req.Dest)
	if err != nil {
		return api.CloudJob{}, err
	}
	names, err := freeNames(taken, srcs, req.Conflict)
	if err != nil {
		return api.CloudJob{}, err
	}
	if err := checkTargets(req.Dest, names); err != nil {
		return api.CloudJob{}, err
	}
	return b.addJob(s.d, req.Kind, nil, func(r *jobRun) error {
		taken, err := b.cloudTaken(r.j.ctx, s, req.Dest) // it may have changed while queued
		if err != nil {
			return err
		}
		names, err := freeNames(taken, srcs, req.Conflict)
		if err != nil {
			return err
		}
		if err := checkTargets(req.Dest, names); err != nil {
			return err
		}
		files, sizes := make([]int, len(srcs)), make([]int64, len(srcs))
		for i, src := range srcs {
			if names[i] == "" {
				continue
			}
			if files[i], sizes[i], err = size(r.j.ctx, src); err != nil {
				return err
			}
			r.update(func(c *api.CloudJob) { c.FilesTotal += files[i]; c.BytesTotal += sizes[i] })
		}
		for _, x := range s.all() {
			if x.touches(req.Dest) && x.d.s != nil && !x.d.s.Status().Paused {
				defer x.d.s.SyncNow() // the sync brings the synced folder up to date
			}
		}
		for i, src := range srcs {
			if names[i] == "" {
				continue
			}
			rel := joinCloud(req.Dest, names[i])
			target := s.p.Remote + ":" + rel
			if src.isDir { // so that an empty folder arrives too
				if err := b.onb.a.runner.MakeDir(r.j.ctx, target); err != nil {
					return err
				}
			}
			if err := r.copy(from(src), target, rclonecmd.CopyOpts{Dir: src.isDir, Immutable: true}, files[i], sizes[i]); err != nil {
				return err
			}
			r.addResult(rel)
		}
		return nil
	})
}
