#!/bin/sh
# On removal (not on upgrade) stop starting the service at login.
# rpm passes 0 on removal, 1+ on upgrade; dpkg passes "remove" or "upgrade".
case "$1" in
0 | remove | purge) systemctl --global disable cloudferry.service >/dev/null 2>&1 || true ;;
esac
exit 0
