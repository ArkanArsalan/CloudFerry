# CloudFerry

Carries your files between your cloud and your desktop, both ways.

## Status

Version 1.0.0 (see [docs/RELEASE-NOTES-1.0.0.md](docs/RELEASE-NOTES-1.0.0.md)). Licensed under Apache-2.0. Test on a throwaway folder first.

## Install

Fedora 45 from COPR (`<fas-user>` is the owner of the COPR project):

```
sudo dnf copr enable <fas-user>/cloudferry
sudo dnf install cloudferry cloudferry-app cloudferry-nautilus
systemctl --user enable --now cloudferry.service
```

From the release tarball (it carries `vendor/` and the built frontend, so no network is needed; needs Go 1.27, rclone):

```
tar xf cloudferry-1.0.0.tar.gz && cd cloudferry-1.0.0
GOFLAGS=-mod=vendor make build                         # bin/cloudferry
(cd app && GOFLAGS=-mod=vendor CGO_ENABLED=0 go build -tags purego,production -trimpath -o ../bin/cloudferry-app .)
```

From source (git checkout): see Build and Desktop app below. Details, upgrade and uninstall: [docs/INSTALL.md](docs/INSTALL.md).

## Quickstart (v0.1, Linux)

Try it on a throwaway folder first, never on files you cannot lose.

Requirements: Fedora (or another systemd Linux), Go 1.27+, rclone 1.69 or newer with a working iCloud remote.

```
make build                       # produces ./bin/cloudferry
mkdir -p ~/.config/cloudferry
cat > ~/.config/cloudferry/config.toml <<'EOF'
[[pair]]
name        = "test"
local       = "~/CloudFerryTest"
provider    = "icloud"
remote      = "icloud"           # your rclone remote
remote_path = "CloudFerry-Test"  # a folder in iCloud Drive
EOF
./bin/cloudferry link test       # preview, then confirm
./bin/cloudferry run             # in a terminal, or: ./bin/cloudferry service install
./bin/cloudferry status
```

Full walkthrough: [docs/TESTING-v0.1.md](docs/TESTING-v0.1.md). End-to-end tests: `make e2e`.

## Documentation

- Product requirements: [docs/PRD.md](docs/PRD.md)
- Architecture: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Install (RPM, source), upgrade, uninstall: [docs/INSTALL.md](docs/INSTALL.md); release checklist: [docs/RELEASE.md](docs/RELEASE.md)

## Build

Requires Go 1.27 or newer.

```
make build   # produces ./bin/cloudferry
make test
make lint
```

## Desktop app (preview)

A window and tray icon that show the live status of the running daemon. It is a separate Go module in `app/` (Wails v3, React); `make test` and `go build ./...` in the root never need it. Choice and reasons: [docs/spikes/desktop-app.md](docs/spikes/desktop-app.md).

Requirements: Go 1.27, node 22 with npm, and the run-time libraries GTK 4 and WebKitGTK 6.0 (`sudo dnf install gtk4 webkitgtk6.0`; usually already there). The default build is cgo-free (`-tags purego`), so no `-devel` packages are needed. On GNOME the tray icon needs the AppIndicator extension.

```
make app-deps    # Wails CLI v3.1.0 (into ~/go/bin; put it on PATH) and npm ci
make app         # builds app/build/bin/cloudferry-app
cloudferry run   # in one terminal: the daemon (the app never starts it)
./app/build/bin/cloudferry-app
```

`make app-dev` runs the frontend with hot reload. If the daemon is not running the app says so and connects by itself when it starts. Closing the window hides it to the tray; use the tray menu to quit.
