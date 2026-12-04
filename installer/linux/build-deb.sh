#!/bin/sh
# Runs inside the installer/linux Docker image (see build.sh). Builds the
# Linux app, the command-line tool and the .deb into dist/.
set -eu
cd "$(dirname "$0")/../.."
VERSION=${VERSION:?}
LDFLAGS="-s -w -X main.version=$VERSION"
OUT=build.noindex/linux
rm -rf "$OUT" && mkdir -p "$OUT" dist/cli

go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/clipsync" .
CGO_ENABLED=0 go build -tags nogui -trimpath -ldflags "$LDFLAGS" -o dist/cli/clipsync-linux-amd64 .

PKG=$OUT/pkg
install -Dm755 "$OUT/clipsync" "$PKG/usr/bin/clipsync"
install -Dm644 installer/linux/clipsync.desktop "$PKG/usr/share/applications/clipsync.desktop"
for s in 16 32 48 64 128 256 512; do
	install -Dm644 "build.noindex/icons/icon_$s.png" "$PKG/usr/share/icons/hicolor/${s}x${s}/apps/clipsync.png"
done
install -Dm644 README.md "$PKG/usr/share/doc/clipsync/README.md"
install -Dm755 installer/linux/prerm "$PKG/DEBIAN/prerm"
install -Dm755 installer/linux/postrm "$PKG/DEBIAN/postrm"
# Libraries the binary links to, as Debian computes them...
mkdir -p "$OUT/shlibs/debian"
printf 'Source: clipsync\n\nPackage: clipsync\nArchitecture: any\n' >"$OUT/shlibs/debian/control"
LINKED=$(cd "$OUT/shlibs" && dpkg-shlibdeps -O -e "$PWD/../clipsync" 2>/dev/null | sed -n 's/^shlibs:Depends=//p')
[ -n "$LINKED" ] || { echo "dpkg-shlibdeps found nothing" >&2; exit 1; }
# ...plus the X11 libraries GLFW loads at run time, which it cannot see.
DEPENDS="$LINKED, libx11-6, libx11-xcb1, libxcursor1, libxrandr2, libxinerama1, libxi6, libxext6, libxrender1, procps, util-linux"

cat >"$PKG/DEBIAN/control" <<CONTROL
Package: clipsync
Version: $VERSION
Architecture: amd64
Maintainer: frozenflux2 <snowflake30518@gmail.com>
Installed-Size: $(du -sk "$PKG/usr" | cut -f1)
Depends: $DEPENDS
Recommends: pkexec | policykit-1, libwayland-cursor0, libwayland-egl1, libxkbcommon0
Section: utils
Priority: optional
Homepage: https://github.com/frozenflux2/clipsync
Description: Sync clipboard text and images between computers
 ClipSync keeps the clipboard of two or more computers in sync, text and
 images, over an encrypted connection. It is made for remote desktop
 sessions (Jump Desktop, AnyDesk, xrdp, VNC) that sync copied text but
 drop images. Runs in the system tray; works with Windows and macOS too.
CONTROL
dpkg-deb --root-owner-group --build "$PKG" "dist/clipsync_${VERSION}_amd64.deb" >/dev/null
echo "built dist/clipsync_${VERSION}_amd64.deb"
