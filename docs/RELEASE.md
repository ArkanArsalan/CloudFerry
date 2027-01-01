# Release checklist

Packaging design (FR-32): one spec, `packaging/rpm/cloudferry.spec`, three packages (`cloudferry`, `cloudferry-app`, `cloudferry-nautilus`). The source tarball carries `vendor/` for both Go modules and the pre-built frontend, so the RPM build needs no network, no npm and no wails CLI. This is also what COPR needs, because COPR builds run offline by default.

## Hotfix (urgent bug in the released version)

Fix it on `main` without bringing along unreleased work from `dev`: `git switch main`, make a branch `fix/<slug>`, fix and test, `git switch main && git merge --squash fix/<slug> && git commit` (message `fix(scope): …`), bump the patch version as above, tag `vX.Y.Z+1`, push `main` and the tag, then bring it back: `git switch dev && git merge main && git push origin dev`.

## Before tagging

- [ ] `docs/TASKS.md` milestone is approved by Arkan; `docs/CHANGELOG.md` is up to date (from v1.0.0 on: `make changelog NEXT=vX.Y.Z` writes `CHANGELOG.md`, D-060).
- [ ] `gofmt -l .` is empty; `go vet ./...`, `GOOS=windows go vet ./...`, `go test ./...`, `make nautilus-test`, `make e2e` pass.
- [x] License: Apache-2.0 (`LICENSE`), set in the spec with the vendored licenses listed in `packaging/rpm/THIRD-PARTY-LICENSES.md`. Re-check that list if dependencies changed.
- [ ] Version bumped: `Version:` in `packaging/rpm/cloudferry.spec` (the Makefile and the tarball name read it; `Release:` back to 1 for a new version) and a new `%changelog` entry.
- [ ] If the app's API types changed: `cd app && wails3 generate bindings -f '-tags purego' -d frontend/bindings -clean=true -ts -i` and commit `app/frontend/bindings` (the tarball build does not regenerate them).
- [ ] Everything is committed: `make tarball` uses `git archive HEAD`.
- [ ] Bundled rclone (D-063): the release workflow downloads `CF_RCLONE_PIN` from `release.yml` with `packaging/fetch-rclone.sh` (checksum-checked). Keep it equal to `CF_RCLONE_PIN` in `ci.yml`, which the tests run against.
- [ ] rclone: if the engine's tested rclone version moved (`repairVersions` in `internal/engine/rclonecmd/recover.go`), update the note and the `Requires: rclone >= ...` line in the spec.

## Windows (only what differs)

The Release workflow builds `CloudFerry-Setup-<version>.exe` (64-bit), tries it on a Windows machine (install, update, downgrade, uninstall) and adds it to the same `SHA256SUMS`. It uses `.github/workflows/windows-installer.yml`, which CI also runs when packaging or the updater changes.

- [ ] Tag only `vX.Y.Z` or `vX.Y.Z-rcN`: the Windows build refuses anything else.
- [ ] Pins: `CF_RCLONE_PIN` is also in `windows-installer.yml` (a step fails if the three differ). Inno Setup (version and SHA256) and Wails are pinned in `packaging/windows/build.ps1`. Microsoft's WebView2 bootstrapper is downloaded at each build and checked by its signature.
- [ ] The installer is not signed. The release notes (`docs/release-notes/RELEASE-NOTES-X.Y.Z.md`) must say that Windows warns about an unknown publisher and that Smart App Control may block it.
- [ ] Before a final release with Windows: try `vX.Y.Z-rc1` on a PC or virtual machine, then publish `rc2` and update to it with the Update button.

## Build and check

```
sudo dnf install rpm-build rpmlint    # once
make rpm
rpmlint dist/rpmbuild/RPMS/*/*.rpm dist/rpmbuild/SRPMS/*.src.rpm
```

- [ ] Expect no errors. Accepted warnings: no-manual-page-for-binary, no-documentation for the app and nautilus packages, and the license placeholder until it is set.
- [ ] Inspect contents: `rpm -qlp dist/rpmbuild/RPMS/x86_64/cloudferry-*.rpm` (and the app and nautilus RPMs). Unit in `/usr/lib/systemd/user/`, extension in `/usr/share/nautilus-python/extensions/`, emblems in `/usr/share/icons/hicolor/scalable/emblems/`.
- [ ] Install on a Fedora 45 VM or toolbox-free test machine, never on a machine whose synced data matters first: `cloudferry --help`, `systemctl --user enable --now cloudferry`, open the app, `cloudferry integration status` shows the system-wide copy, `cloudferry service install` says "Not needed".
- [ ] `sudo dnf remove` leaves config, state and trash alone (see `docs/INSTALL.md`).

## Publish v1.0.0 (COPR and GitHub), steps for Arkan

CloudFerry does not run any of these. COPR builds from the GitHub repo with the "Make srpm" method: it clones the repo, runs `make -f .copr/Makefile srpm`, which builds the offline tarball (`make tarball`) and the SRPM (`rpmbuild -bs`), then builds the RPMs offline in a chroot. The `make srpm` step is untested on the dev machine (no rpm-build there); do `sudo dnf install rpm-build && make srpm` once first if you want to check it.

1. Create a Fedora Account (FAS) at https://accounts.fedoraproject.org, and log in to https://copr.fedorainfracloud.org.
2. New project, name `cloudferry`. Chroots: `fedora-45-x86_64` (and `fedora-rawhide-x86_64`). Under Settings, "Additional packages for the SRPM build": `git golang nodejs npm rpm-build tar gzip` (the srpm stage runs `go mod vendor` and `npm ci`, so it needs network, which that stage has). Leave "Enable internet access during builds" off for the RPM build; the tarball is self-contained.
3. Make sure everything is committed and pushed to https://github.com/ArkanArsalan/CloudFerry, then tag: `git tag v1.0.0 && git push origin v1.0.0`. (`make tarball` uses `git archive HEAD`, so the tag and the built commit must match.)
4. In the project: Packages, New package, source type "SCM". Clone URL `https://github.com/ArkanArsalan/CloudFerry.git`, committish `v1.0.0`, subdirectory empty, spec file empty, "Build SRPM with" = `make srpm`, and the srpm method path `.copr/Makefile`. Submit the build. (Optional: turn on auto-rebuild via webhook, or build by hand per tag.)
5. After it succeeds, on a clean Fedora 45 machine: `sudo dnf copr enable <fas-user>/cloudferry`, `sudo dnf install cloudferry cloudferry-app cloudferry-nautilus`, and run the checks from "Build and check". Then replace `<fas-user>` in `README.md` and `docs/INSTALL.md` with your FAS name and commit.
6. GitHub release with the tarball: `make tarball` (writes `dist/cloudferry-1.0.0.tar.gz`), then `gh release create v1.0.0 dist/cloudferry-1.0.0.tar.gz --title "CloudFerry 1.0.0" --notes-file docs/release-notes/RELEASE-NOTES-1.0.0.md`.

Real-iCloud testing is still pending at 1.0.0 (stated in the release notes); do it before announcing.

For later versions (D-060, D-061), released from `dev`:

```
git switch dev && git pull
make changelog NEXT=vX.Y.Z            # needs git-cliff; rewrites CHANGELOG.md
# bump Version: and %changelog in packaging/rpm/cloudferry.spec
git commit -am "chore(release): vX.Y.Z" && git push origin dev
git switch main && git pull
git merge --no-ff dev -m "chore(release): vX.Y.Z"   # a normal merge, never a squash
git tag vX.Y.Z && git push origin main vX.Y.Z
git switch dev && git merge --ff-only main && git push origin dev   # keep dev level with main
```

Pick the version from the commits since the last release: only `fix` → patch, any `feat` → minor, a breaking change → major. To test packages before a release, tag `vX.Y.Z-rc1` on `dev` (a pre-release). The Release workflow writes the GitHub release notes from the commits, putting `docs/release-notes/RELEASE-NOTES-X.Y.Z.md` first if you wrote one. Then rebuild in COPR with the new committish (the GitHub release is created by the workflow, no manual `gh release create`). The binary's version string comes from the spec (`-X main.version=%{version}-%{release}`); `make build` uses `git describe` of the tag.
