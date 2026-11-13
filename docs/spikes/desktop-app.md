# Spike: desktop app framework (T-0.5.1)

Date 2026-11-14. Question: Wails v2 or v3 for the CloudFerry app (webview UI, tray with menu on GNOME, single instance, hide-to-tray on close, Linux build)?

## Facts (read from the Go module cache, checked by building)
- Released versions: v2 latest `v2.17.1`; v3 is no longer alpha: `v3.0.0` and `v3.1.0` (2026-11-01) are stable tags, plus nightlies. Both need Go 1.26+.
- **v2**: Linux needs cgo and `webkit2gtk-4.0` by default (`-tags webkit2_41` for 4.1) plus `gtk3-devel`. Has `SingleInstanceLock` and `HideWindowOnClose`. **No system tray in the API** (only an old `menu.TrayMenu` type, no Linux implementation). A tray would need a second library (for example fyne-io/systray) that also wants GTK/AppIndicator and fights v2's main loop: real risk.
- **v3.1.0**: tray is built in (`app.SystemTray`): icon, menu, click handler, tooltip; on Linux it speaks the StatusNotifierItem D-Bus protocol itself (pure Go, `godbus`), which the GNOME AppIndicator extension shows. Single instance is built in (`SingleInstanceOptions`, `OnSecondInstanceLaunch`). Hide on close: `RegisterHook(events.Common.WindowClosing, ...)` with `Hide()` + `Cancel()`. Services: exported methods of a Go struct become typed TypeScript calls (`wails3 generate bindings`); events via `app.Event.Emit`.
- v3 on Linux uses GTK 4 + WebKitGTK 6.0 by default (GTK 3 + webkit2gtk-4.1 only with `-tags gtk3`). It also has a **cgo-free `purego` backend** (`-tags purego`, `CGO_ENABLED=0`) that loads `libgtk-4` and `libwebkitgtk-6.0` at run time.
- On this machine `libgtk-4`, `libwebkitgtk-6.0` and `libwebkit2gtk-4.1` runtime libraries are installed, but no `-devel` for webkit. A normal (cgo) v3 build fails with `Package webkitgtk-6.0 was not found in the pkg-config search path`. The purego build needs no dev packages: `make app` produced an 11 MB binary here (`wails3 doctor` also reports "ready"). The built binary connected to a fake daemon socket and loaded the frontend (events, status and history requests seen).

## Decision
**Wails v3.1.0, built with `-tags purego`** (no cgo, no webkit dev packages; the root module never needs them). A cgo build is the fallback: `sudo dnf install gtk4-devel webkitgtk6.0-devel` and drop the tag (or `-tags gtk3` with `webkit2gtk4.1-devel gtk3-devel`).

## UNVERIFIED
- That the tray icon and menu show up in the GNOME top bar (no way to look at the screen from the build session; D-Bus session was not reachable in the smoke test). Stakeholder to check.
- Window look and hide-on-close behavior on Wayland; the app only had a headless-ish smoke run.
- The purego backend is labelled "experimental" in the Wails v3 template. Risk: a bug in dlopen-bound GTK calls. Mitigation: switching to the cgo backend is a build flag, no code change.
- Packaging (v0.6) must declare runtime dependencies `gtk4` and `webkitgtk6.0` (Fedora names).
