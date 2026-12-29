#!/bin/sh
# pacman runs this on an upgrade instead of postinstall.sh. Version 1.0.0 enabled
# the service for everybody, which would override the Settings switch.
systemctl --global disable cloudferry.service >/dev/null 2>&1 || true
