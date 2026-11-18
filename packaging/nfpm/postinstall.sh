#!/bin/sh
# Start the CloudFerry background service at every user's login.
# (Users who are logged in now get it at their next login, or as soon as they open the app.)
systemctl --global enable cloudferry.service >/dev/null 2>&1 || true
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/share/applications || true
command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
exit 0
