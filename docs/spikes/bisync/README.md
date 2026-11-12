# bisync spike scripts

Shell scripts that reproduce the experiments in `../bisync.md` (rclone 1.75.2, `rclone bisync` between two local
directories). They exist to re-check behaviour when rclone is upgraded. They are not part of the product.

## Safety rules (read before running anything)

- **Never point these scripts at a real remote.** They never pass a remote name (nothing with a colon) to rclone, and
  they must not be edited to do so. This machine may have live remotes and mounts (`icloud:`, `onedrive:`,
  `~/iCloud`, `~/OneDrive`): the scripts never touch them.
- Every script takes one argument: a **new** directory under `${TMPDIR:-/tmp}`, an absolute path made only of
  `[A-Za-z0-9._/-]`, never under `$HOME` or `/home`. `lib.sh` refuses anything else, creates the directory and a
  sentinel file `.cloudferry-spike`, and refuses an existing non-empty directory without that sentinel.
- Every rclone call runs through `lib.sh` (`rc`, `rc_exec`, `rc_env`): `env -i`, a private `HOME`, a private empty
  `rclone.conf`, `--workdir` inside the spike directory. Before anything else `lib.sh` checks that
  `rclone listremotes` prints nothing and `rclone config file` is the private config, otherwise it stops.
- Every `rm -rf` goes through `rmtree`, which refuses a path that does not resolve inside the spike directory.
- No process is signalled by name or pattern. Scripts that interrupt rclone start it as a background child
  (`( rc_exec bisync ... ) & PID=$!`) and signal exactly that PID.
- `r5.sh` and `r6.sh` mount tmpfs. They re-run themselves inside `unshare -rm --propagation private` (a private
  mount namespace; nothing is visible outside it) and refuse to mount anywhere else. If `unshare -rm` does not work
  they print `SKIP` and exit 0.

## Running one

```
./a.sh /tmp/cf-spike-1          # first run without --resync
./r1.sh /tmp/cf-spike-1         # reuse the same directory: scenarios recreate their own sN subdirectories
```

Needs `bash`, `rclone` (in `/usr/bin` or `/bin`), `python3`, `jq` (j scripts), GNU coreutils. Output goes to the
terminal; extra files land in `<dir>/out/`. `h1.sh` needs a signal argument (`KILL`, `TERM`, `INT`, `TERM2`),
`h2.sh` needs signal and variant. `h4.sh` takes about 5 minutes. `h*.sh` and `m.sh` create 40 to 200 MB files.

## Scripts

| Script | Covers |
|---|---|
| `lib.sh` | isolation, helpers (`fresh`, `linked`, `bs`, `tree`, `rmtree`, `need_ns`, `nsmount`), baseline flags |
| `a` | first run without `--resync` |
| `b`, `b2`, `b3` | first link, `--resync` modes, dry-run, `--backup-dir2`, `rclone check` plus rename, re-link |
| `c` | normal operations after link |
| `d` | conflicts |
| `e`, `e2` | delete guard, empty or missing side |
| `f` | `--check-access` |
| `g` | local trash (`--backup-dir1`) |
| `h1` to `h6` | interruption, locks, `.partial` files |
| `i`, `i2` | exit codes, per-file errors |
| `j`, `j2` | JSON log |
| `k` | filters |
| `l` | case and Unicode |
| `m` | timing |
| `flake` | the resync "out of sync" probe (see `r4.sh` for the cause) |
| `r1` | delete guard: entry counting, strictly greater, `--max-delete 100`, `RCLONE_*` environment |
| `r2` | `--suffix-keep-extension`, `--resilient` on and off, `--ignore-errors` |
| `r3` | file changed during upload, directory replaced by file, symlinked trash, filters `.md5`, special files |
| `r4` | mtime precision and `--resync`, backend flag changes state names, path length |
| `r5` | trash on another filesystem, trash full (needs `unshare -rm`) |
| `r6` | mount point inside the sync folder (needs `unshare -rm`) |

`evidence/` holds trimmed outputs of the key observations that the document cites.
