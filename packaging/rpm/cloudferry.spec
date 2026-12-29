# CloudFerry RPM for Fedora 45 (FR-32, D-035).
#
# Three packages from one source:
#   cloudferry          CLI + daemon, systemd user unit (needs rclone)
#   cloudferry-app      desktop app (Wails, purego: GTK 4 + WebKitGTK 6.0 loaded at run time)
#   cloudferry-nautilus Nautilus extension + emblems (noarch)
# Source0 is made by "make tarball": git tree + vendor/ (both Go modules) + pre-built
# app/frontend/dist, so the build needs no network, npm or wails CLI.

# Go binaries are built stripped (-s -w); there is nothing for debuginfo.
%global debug_package %{nil}

Name:           cloudferry
Version:        1.0.0
Release:        1%{?dist}
Summary:        Two-way cloud file sync for iCloud Drive, OneDrive and Google Drive
# CloudFerry is Apache-2.0. The binaries also contain vendored Go modules and the frontend
# (see packaging/rpm/THIRD-PARTY-LICENSES.md): MIT, BSD-2-Clause, BSD-3-Clause, ISC.
License:        Apache-2.0 AND MIT AND BSD-2-Clause AND BSD-3-Clause AND ISC
URL:            https://github.com/ArkanArsalan/CloudFerry
Source0:        %{name}-%{version}.tar.gz

BuildRequires:  golang >= 1.27
BuildRequires:  systemd-rpm-macros
# rclone 1.75.x is what the engine is tested against (bisync recovery is pinned to 1.75.2);
# 1.69 is the oldest that works at all. Fedora ships a recent rclone.
Requires:       rclone >= 1.69
Requires:       systemd
Recommends:     libsecret
Recommends:     %{name}-app = %{version}-%{release}
Recommends:     %{name}-nautilus = %{version}-%{release}

%description
CloudFerry carries your files between your cloud and your desktop, both ways.
This package has the cloudferry command and the sync daemon, plus the systemd
user service. Start it with: systemctl --user start cloudferry.service
(or open the app). It then starts at login unless you switch that off in Settings.

%package app
Summary:        CloudFerry desktop app (window and tray icon)
Requires:       %{name} = %{version}-%{release}
# Loaded with dlopen by the purego build, so rpm cannot detect them.
Requires:       gtk4
Requires:       webkitgtk6.0

%description app
The CloudFerry window and tray icon: connect iCloud, OneDrive or Google Drive, choose folders, see sync
status, restore trashed files. It talks to the running daemon. On GNOME the tray
icon needs the AppIndicator extension.

%package nautilus
Summary:        CloudFerry sync status in Nautilus
BuildArch:      noarch
Requires:       %{name} = %{version}-%{release}
Requires:       nautilus-python

%description nautilus
Sync status emblems, a "Sync status" column and right-click actions for
CloudFerry folders in Nautilus (Files).

%prep
%autosetup -n %{name}-%{version}

%build
export GOTOOLCHAIN=local GOFLAGS=-mod=vendor CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -X main.version=%{version}-%{release}" -o bin/cloudferry ./cmd/cloudferry
cd app
go build -tags purego,production -trimpath -ldflags "-s -w" -o ../bin/cloudferry-app .

%check
export GOTOOLCHAIN=local GOFLAGS=-mod=vendor CGO_ENABLED=0
go test ./internal/config/... ./internal/trash/...

%install
install -Dpm 0755 bin/cloudferry %{buildroot}%{_bindir}/cloudferry
install -Dpm 0755 bin/cloudferry-app %{buildroot}%{_bindir}/cloudferry-app
install -Dpm 0644 packaging/systemd/cloudferry.service %{buildroot}%{_userunitdir}/cloudferry.service
install -Dpm 0644 packaging/desktop/cloudferry-app.desktop %{buildroot}%{_datadir}/applications/cloudferry-app.desktop
install -Dpm 0644 packaging/desktop/cloudferry-autostart.desktop \
    %{buildroot}%{_sysconfdir}/xdg/autostart/io.github.arkanarsalan.cloudferry.desktop
install -Dpm 0644 app/build/appicon.svg %{buildroot}%{_datadir}/icons/hicolor/scalable/apps/cloudferry.svg
install -Dpm 0644 integrations/nautilus/cloudferry_nautilus.py \
    %{buildroot}%{_datadir}/nautilus-python/extensions/cloudferry_nautilus.py
for f in integrations/nautilus/icons/hicolor/scalable/emblems/*.svg; do
    install -Dpm 0644 "$f" %{buildroot}%{_datadir}/icons/hicolor/scalable/emblems/$(basename "$f")
done

%files
%license LICENSE packaging/rpm/THIRD-PARTY-LICENSES.md
%doc README.md
%{_bindir}/cloudferry
%{_userunitdir}/cloudferry.service

%files app
%license LICENSE packaging/rpm/THIRD-PARTY-LICENSES.md
%{_bindir}/cloudferry-app
%{_datadir}/applications/cloudferry-app.desktop
%config(noreplace) %{_sysconfdir}/xdg/autostart/io.github.arkanarsalan.cloudferry.desktop
%{_datadir}/icons/hicolor/scalable/apps/cloudferry.svg

%files nautilus
%license LICENSE
%{_datadir}/nautilus-python/extensions/cloudferry_nautilus.py
%{_datadir}/icons/hicolor/scalable/emblems/emblem-cloudferry-*.svg

%changelog
* Sun Nov 15 2026 CloudFerry packager <noreply@example.invalid> - 1.0.0-1
- 1.0.0: first public release. Apache-2.0, home folders, Fedora Link default
- COPR build through the make srpm method

* Sat Nov 14 2026 CloudFerry packager <noreply@example.invalid> - 0.6.0-1
- First RPM
