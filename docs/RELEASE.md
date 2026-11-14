# Release checklist

Packaging design (FR-32): one spec, `packaging/rpm/cloudferry.spec`, three packages (`cloudferry`, `cloudferry-app`, `cloudferry-nautilus`). The source tarball carries `vendor/` for both Go modules and the pre-built frontend, so the RPM build needs no network, no npm and no wails CLI. This is also what COPR needs, because COPR builds run offline by default.

## Before tagging

- [ ] `docs/TASKS.md` milestone is approved by Bezon; `docs/CHANGELOG.md` is up to date.
- [ ] `gofmt -l .` is empty; `go vet ./...`, `GOOS=windows go vet ./...`, `go test ./...`, `make nautilus-test`, `make e2e` pass.
- [ ] A license is chosen (PRD Q9) and set in the spec (`License:` and `%license`). The spec still says `LicenseRef-TODO`.
- [ ] Version bumped: `Version:` in `packaging/rpm/cloudferry.spec` (the Makefile reads it; `Release:` back to 1 for a new version) and a new `%changelog` entry.
- [ ] If the app's API types changed: `cd app && wails3 generate bindings -f '-tags purego' -d frontend/bindings -clean=true -ts -i` and commit `app/frontend/bindings` (the tarball build does not regenerate them).
- [ ] Everything is committed: `make tarball` uses `git archive HEAD`.
- [ ] rclone: if the engine's tested rclone version moved (`repairVersions` in `internal/engine/rclonecmd/recover.go`), update the note and the `Requires: rclone >= ...` line in the spec.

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

## Publish (COPR)

- [ ] `git tag vX.Y.Z && git push --tags`.
- [ ] Build the SRPM from the tarball: `rpmbuild -bs --define "_topdir $PWD/dist/rpmbuild" packaging/rpm/cloudferry.spec` (after `make tarball` and copying it to `dist/rpmbuild/SOURCES/`; `make rpm` does this).
- [ ] Upload: `copr-cli build OWNER/cloudferry dist/rpmbuild/SRPMS/cloudferry-*.src.rpm` for fedora-45 (and `fedora-rawhide`). TODO(Bezon): create the COPR project and put its name in `docs/INSTALL.md`.
- [ ] Install from COPR on a clean machine and run the checks above.
- [ ] Create the GitHub release with the tarball attached and the changelog entry as notes.
