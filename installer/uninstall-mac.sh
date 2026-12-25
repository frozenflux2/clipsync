#!/bin/sh
# Removes ClipSync from this Mac for the current user: the app, its login
# item, and everything it stored. Used by "Uninstall ClipSync.app" in the DMG
# and by the app's own "Uninstall ClipSync…" menu item.
#
#   uninstall-mac.sh [/path/to/ClipSync.app ...]
#
# With no paths it removes ClipSync.app from /Applications and ~/Applications.
# A path is only removed if it really is ClipSync (checked by bundle ID).
set -u
ID=dev.clipsync.ClipSync
L="$HOME/Library"

# Stop the app, and wait for it so it cannot write anything back.
if pkill -x ClipSync 2>/dev/null; then
	i=0
	while pgrep -x ClipSync >/dev/null 2>&1 && [ $i -lt 50 ]; do
		sleep 0.1
		i=$((i + 1))
	done
	pkill -9 -x ClipSync 2>/dev/null
fi

# Start at login.
launchctl bootout "gui/$(id -u)/$ID" 2>/dev/null
rm -f "$L/LaunchAgents/$ID.plist"

# Settings, secret, log and received files; what Fyne (the GUI toolkit) and macOS keep.
rm -rf "$L/Application Support/clipsync" \
	"$L/Caches/clipsync" \
	"$L/Preferences/fyne/$ID" \
	"$L/Caches/fyne/$ID" \
	"$L/Caches/$ID" \
	"$L/HTTPStorages/$ID" \
	"$L/Saved Application State/$ID.savedState"
rmdir "$L/Preferences/fyne" "$L/Caches/fyne" 2>/dev/null
defaults delete "$ID" >/dev/null 2>&1
rm -f "$L/Preferences/$ID.plist"

# The app itself, to the Trash.
[ $# -eq 0 ] && set -- "/Applications/ClipSync.app" "$HOME/Applications/ClipSync.app"
for app in "$@"; do
	[ -d "$app" ] || continue
	[ "$(defaults read "$app/Contents/Info" CFBundleIdentifier 2>/dev/null)" = "$ID" ] || continue
	/usr/bin/trash "$app" 2>/dev/null || rm -rf "$app"
done
exit 0
