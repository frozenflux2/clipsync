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

echo "--- server log"; cat "$T/server.log"
echo "--- client log"; cat "$T/client.log"
exit $failed
