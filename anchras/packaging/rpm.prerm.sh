#!/bin/sh
# $1 == 0 on removal, 1 on upgrade.
if [ "$1" -eq 0 ] && command -v systemctl >/dev/null; then
	systemctl --no-reload disable --now anchras-node.service >/dev/null 2>&1 || :
fi
