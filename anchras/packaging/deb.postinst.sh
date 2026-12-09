#!/bin/sh
# As release/deb/debian.postinst.sh, for anchras-node.service: enabled only
# if it was enabled before, restarted on upgrade.
if [ "$1" = "configure" ] || [ "$1" = "abort-upgrade" ] || [ "$1" = "abort-deconfigure" ] || [ "$1" = "abort-remove" ] ; then
	deb-systemd-helper unmask 'anchras-node.service' >/dev/null || true
	if deb-systemd-helper --quiet was-enabled 'anchras-node.service'; then
		deb-systemd-helper enable 'anchras-node.service' >/dev/null || true
	else
		deb-systemd-helper update-state 'anchras-node.service' >/dev/null || true
	fi

	if [ -d /run/systemd/system ]; then
		systemctl --system daemon-reload >/dev/null || true
		deb-systemd-invoke try-restart 'anchras-node.service' >/dev/null || true
	fi
fi
