#!/bin/sh
# Start at login is per user: the daemon enables its own service according to the
# Settings switch (on by default). Remove the global enable of older packages.
systemctl --global disable cloudferry.service >/dev/null 2>&1 || true
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/share/applications || true
command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
exit 0
