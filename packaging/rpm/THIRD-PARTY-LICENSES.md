# Third-party licenses

CloudFerry itself is Apache-2.0 (see LICENSE). The binaries bundle the modules below
(source and full license texts are in `vendor/` and `app/vendor/` of the source tarball).

| License | Components |
|---|---|
| Apache-2.0 | github.com/ebitengine/purego |
| MIT | github.com/BurntSushi/toml, github.com/dustin/go-humanize, github.com/go-ole/go-ole, github.com/mattn/go-isatty, github.com/ncruces/go-strftime, github.com/wailsapp/wails/v3; frontend: react, react-dom, @wailsio/runtime |
| BSD-2-Clause | github.com/godbus/dbus/v5 |
| BSD-3-Clause | github.com/fsnotify/fsnotify, github.com/google/uuid, github.com/remyoudompheng/bigfft, golang.org/x/sys, golang.org/x/term, golang.org/x/text, modernc.org/libc, modernc.org/mathutil, modernc.org/memory, modernc.org/sqlite |
| ISC | github.com/coder/websocket, wails webview2 loader |

Regenerate this list when dependencies change (`vendor/modules.txt`, `app/vendor/modules.txt`, `app/frontend/package.json`).
