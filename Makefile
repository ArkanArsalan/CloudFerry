VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

# Desktop app (preview): a separate Go module in app/, built with Wails v3 (docs/spikes/desktop-app.md).
WAILS_VERSION := v3.1.0
# purego: no cgo, no GTK/WebKit dev packages; the app loads GTK 4 and WebKitGTK 6.0 at run time.
APP_TAGS := purego,production

nautilus-test:
	python3 -m unittest discover integrations/nautilus/tests

.PHONY: selftest nautilus-test build test e2e race lint clean app-deps app app-frontend app-windows app-dev app-dev-live tarball rpm srpm install uninstall release hooks changelog

# Per-user install from source, no sudo (scripts/install.sh). Options: make install ARGS="--nautilus".
install:
	scripts/install.sh $(ARGS)

uninstall:
	scripts/uninstall.sh $(ARGS)

# Sandboxed end-to-end self-test (fake HOME, local directory as the cloud; docs/testing/TESTING-v1.0.md).
selftest: build
	scripts/selftest.sh
	scripts/selftest-features.sh

# Check commit messages locally (Conventional Commits, CONTRIBUTING.md).
hooks:
	git config core.hooksPath scripts/hooks

# Rewrite CHANGELOG.md from the commit messages (needs git-cliff: cargo install git-cliff).
# Run before tagging a release: make changelog NEXT=v1.2.0
changelog:
	git cliff --config cliff.toml $(if $(NEXT),--tag $(NEXT)) -o CHANGELOG.md

build:
	go build -ldflags "$(LDFLAGS)" -o bin/cloudferry ./cmd/cloudferry

test:
	go test ./...
	$(MAKE) nautilus-test

e2e:
	go test -count=1 ./test/e2e/

race:
	go test -race ./...

lint:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...

clean:
	rm -rf bin dist app/build/bin app/frontend/dist

# The Wails CLI itself is built without cgo, so it needs no GTK/WebKit dev packages either.
app-deps:
	CGO_ENABLED=0 go install -tags purego github.com/wailsapp/wails/v3/cmd/wails3@$(WAILS_VERSION)
	cd app/frontend && npm ci

app: app-frontend
	cd app && CGO_ENABLED=0 go build -tags $(APP_TAGS) -trimpath -ldflags "-s -w" -o build/bin/cloudferry-app .

app-frontend:
	cd app && wails3 generate bindings -f '-tags purego' -d frontend/bindings -clean=true -ts -i
	cd app/frontend && npm run build

# The Windows app, cross-compiled from Linux without cgo. The icon, the version and the manifest are
# linked from a .syso file that is made here and removed again. -H windowsgui: no console window.
WIN_VERSION = $(or $(shell echo '$(VERSION)' | sed -n 's/^v*\([0-9]*\.[0-9]*\.[0-9]*\).*/\1/p'),0.0.0)

app-windows: app-frontend
	mkdir -p app/build/bin
	sed 's/@VERSION@/$(WIN_VERSION)/g' app/build/windows/info.json > app/build/bin/info.json
	cd app && wails3 generate syso -arch amd64 -icon build/windows/icon.ico -manifest build/windows/app.manifest -info build/bin/info.json -out rsrc_windows_amd64.syso
	cd app && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -trimpath -ldflags "-s -w -H windowsgui" -o build/bin/cloudferry-app.exe .
	rm app/rsrc_windows_amd64.syso

# Dev copy of the desktop app with its OWN daemon (scripts/app-dev.sh): own socket, config and data in
# .dev-sandbox/, starts with no folders linked, never touches your real folders or iCloud. Runs next to
# the installed app. Vite on port 9246, window titled "CloudFerry TEST".
app-dev:
	scripts/app-dev.sh

# Same window, but connected to the daemon that is really running for you. Its buttons act on your
# real folders.
app-dev-live:
	mkdir -p app/frontend/dist && touch app/frontend/dist/.keep
	cd app/frontend && VITE_CLOUDFERRY_LIVE=1 npm run dev -- --port 9246 --strictPort & VITE=$$!; trap 'kill $$VITE' EXIT; \
	cd app && CLOUDFERRY_APP_DEV=1 FRONTEND_DEVSERVER_URL=http://127.0.0.1:9246 CGO_ENABLED=0 go run -tags purego .

# Packaging (FR-32, docs/RELEASE.md). The package version comes from the spec file; the spec
# stamps the same number into the binary (-X main.version). `make build` uses git describe (VERSION above).
SPEC := packaging/rpm/cloudferry.spec
PKG_VERSION := $(shell awk '/^Version:/{print $$2}' $(SPEC))

# Ready-built download for a GitHub release (docs/RELEASE.md). VERSION=1.0.0-rc1 or the tag.
release: build app
	packaging/make-release.sh $(patsubst v%,%,$(VERSION))

# Source tarball: committed tree (git archive HEAD) + vendor/ + pre-built frontend. Needs network and npm.
tarball:
	packaging/make-tarball.sh $(PKG_VERSION)

# Source RPM only (also used by .copr/Makefile). outdir is where the .src.rpm lands.
outdir ?= $(CURDIR)/dist/srpm
srpm:
	@command -v rpmbuild >/dev/null || { echo "rpmbuild not found. Install it with: sudo dnf install rpm-build"; exit 1; }
	$(MAKE) tarball
	rm -rf dist/srpmbuild && mkdir -p dist/srpmbuild/SOURCES "$(outdir)"
	cp dist/cloudferry-$(PKG_VERSION).tar.gz dist/srpmbuild/SOURCES/
	rpmbuild -bs --define "_topdir $(CURDIR)/dist/srpmbuild" --define "_srcrpmdir $(outdir)" $(SPEC)
	@echo "SRPM in $(outdir)"

# Local RPM build in a throwaway _topdir (dist/rpmbuild). Never installs anything.
rpm:
	@command -v rpmbuild >/dev/null || { echo "rpmbuild not found. Install it with: sudo dnf install rpm-build"; exit 1; }
	$(MAKE) tarball
	rm -rf dist/rpmbuild && mkdir -p dist/rpmbuild/SOURCES
	cp dist/cloudferry-$(PKG_VERSION).tar.gz dist/rpmbuild/SOURCES/
	rpmbuild -ba --define "_topdir $(CURDIR)/dist/rpmbuild" $(SPEC)
	@echo "RPMs: dist/rpmbuild/RPMS and dist/rpmbuild/SRPMS"
