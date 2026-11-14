# CloudFerry Nautilus extension

Status emblems and a "Sync status" column for files inside a CloudFerry sync pair.
Needs `nautilus-python` (API 4.x, Nautilus 49+). Read-only: it only asks the daemon for status.
With the daemon stopped nothing is shown and browsing is unaffected.

## Manual install (until `cloudferry integration install`)

```
mkdir -p ~/.local/share/nautilus-python/extensions ~/.local/share/icons/hicolor
cp integrations/nautilus/cloudferry_nautilus.py ~/.local/share/nautilus-python/extensions/
cp -r integrations/nautilus/icons/hicolor/* ~/.local/share/icons/hicolor/
gtk-update-icon-cache ~/.local/share/icons/hicolor   # optional
nautilus -q
```

Uninstall: remove the two copied items and run `nautilus -q`.

## Tests

`make nautilus-test` (or `python3 -m unittest discover integrations/nautilus/tests`). No Nautilus needed.
