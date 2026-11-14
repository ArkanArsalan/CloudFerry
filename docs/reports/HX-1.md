# HX-1 Second, independent mount check (data safety, defence in depth)

**What changed.** `CheckSyncDir` now also runs `statfs(2)` on the folder (or its nearest existing parent) after the mountinfo check; either can reject. Rejected types (magic numbers verified against `/usr/include/linux/magic.h` and statfs(2)): FUSE (covers davfs, glusterfs, virtiofs, rclone mounts such as `~/iCloud`), NFS, CIFS, SMB2, SMB, 9P, Ceph, AFS, NCP, Coda. A failing statfs rejects (fails closed). Linux only. Found by the Flatpak spike (an incomplete mount table could hide a FUSE mount).

**Tests.** 3 new; the GNOME document portal (`/run/user/$UID/doc`, FUSE) is rejected, checked read-only. gofmt, vet (linux, windows, darwin), tests: clean (Planner run).

**Known limit.** Inner mounts below the folder are still found only through mountinfo (statfs would need a directory walk).
