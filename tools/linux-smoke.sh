#!/bin/sh
# End-to-end test of the real Linux clipboard path, without a desktop: two
# virtual X servers (so two separate clipboards), ClipSync as server on one
# and client on the other, and xclip copying and pasting on each side.
# Runs in the installer/linux Docker image:
#
#   docker run --rm --platform linux/amd64 -v "$PWD:/src" -w /src clipsync-linux-build tools/linux-smoke.sh
set -u
BIN=${1:-build.noindex/linux/clipsync}
IMG=${2:-build.noindex/icons/icon_64.png}
T=$(mktemp -d)
failed=0

Xvfb :1 -screen 0 640x480x24 >/dev/null 2>&1 &
Xvfb :2 -screen 0 640x480x24 >/dev/null 2>&1 &
sleep 1
CLIPSYNC_SECRET=$(head -c 32 /dev/urandom | base64 | tr -d '\n')
export CLIPSYNC_SECRET
DISPLAY=:1 HOME=$T/a "$BIN" serve -listen 127.0.0.1:7979 -v >"$T/server.log" 2>&1 &
sleep 1
DISPLAY=:2 HOME=$T/b "$BIN" connect -server 127.0.0.1:7979 -v >"$T/client.log" 2>&1 &

wait_for() { # up to 8 s
	i=0
	while [ $i -lt 40 ]; do
		sh -c "$1" && return 0
		sleep 0.2
		i=$((i + 1))
	done
	return 1
}
check() {
	if wait_for "$2"; then echo "PASS  $1"; else echo "FAIL  $1"; failed=1; fi
}

check "client connects" "grep -q 'connected to' $T/client.log"

printf 'hello from display 1' | DISPLAY=:1 xclip -selection clipboard
check "text   server -> client" "[ \"\$(DISPLAY=:2 xclip -o -selection clipboard 2>/dev/null)\" = 'hello from display 1' ]"

DISPLAY=:2 xclip -selection clipboard -t image/png -i "$IMG"
check "image  client -> server" "DISPLAY=:1 xclip -o -selection clipboard -t image/png 2>/dev/null | cmp -s - $IMG"

printf 'ünïcødé ✓ from display 2' | DISPLAY=:2 xclip -selection clipboard
check "text   client -> server (UTF-8)" "[ \"\$(DISPLAY=:1 xclip -o -selection clipboard 2>/dev/null)\" = 'ünïcødé ✓ from display 2' ]"

DISPLAY=:1 xclip -selection clipboard -t image/png -i "$IMG"
check "image  server -> client" "DISPLAY=:2 xclip -o -selection clipboard -t image/png 2>/dev/null | cmp -s - $IMG"

# Files and folders, as a file manager copies them. What arrives is a list of
# local copies, in the formats GNOME's and KDE's file managers read.
mkdir -p "$T/src/My Folder/sub"
echo one >"$T/src/one.txt"
echo two >"$T/src/My Folder/sub/two.txt"
paste() { # DISPLAY: the first pasted path
	DISPLAY=$1 xclip -o -selection clipboard -t text/uri-list 2>/dev/null | head -1 | tr -d '\r' | sed 's|^file://||; s|%20| |g'
}
pasted() { # DISPLAY FILE-INSIDE CONTENT
	p=$(paste "$1")
	case "$p" in "$T"/[ab]/*) [ "$(cat "$p$2" 2>/dev/null)" = "$3" ] ;; *) false ;; esac
}
check_pasted() { # NAME DISPLAY FILE-INSIDE CONTENT
	i=0
	while [ $i -lt 40 ]; do
		pasted "$2" "$3" "$4" && echo "PASS  $1" && return
		sleep 0.2
		i=$((i + 1))
	done
	echo "FAIL  $1"
	failed=1
}
printf 'file://%s\r\n' "$T/src/one.txt" | DISPLAY=:1 xclip -selection clipboard -t text/uri-list
check_pasted "file   server -> client" :2 "" one
# A remote desktop app that syncs text puts the file's name or a link there.
printf 'one.txt' | DISPLAY=:2 xclip -selection clipboard
check_pasted "file   put back after its name replaced it" :2 "" one
printf 'file:///C:/Users/me/one.txt' | DISPLAY=:2 xclip -selection clipboard
check_pasted "file   put back after a link replaced it" :2 "" one
printf 'file://%s\r\n' "$T/src/My%20Folder" | DISPLAY=:2 xclip -selection clipboard -t text/uri-list
check_pasted "folder client -> server" :1 /sub/two.txt two
check "folder, GNOME format" "DISPLAY=:1 xclip -o -selection clipboard -t x-special/gnome-copied-files | head -1 | grep -qx copy"
printf 'text after files' | DISPLAY=:1 xclip -selection clipboard
check "text   after files" "[ \"\$(DISPLAY=:2 xclip -o -selection clipboard 2>/dev/null)\" = 'text after files' ]"

echo "--- server log"; cat "$T/server.log"
echo "--- client log"; cat "$T/client.log"
# xclip stays behind to serve what it copied, and would keep a pipe open.
kill $(jobs -p) 2>/dev/null
pkill -x xclip
exit $failed
