#!/bin/sh
# $1 == 1 on install, 2 on upgrade.
if command -v systemctl >/dev/null; then
	systemctl daemon-reload >/dev/null 2>&1 || :
	if [ "$1" -ge 2 ]; then
		systemctl try-restart anchras-node.service >/dev/null 2>&1 || :
	fi
fi
