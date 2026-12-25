#!/bin/sh
# Builds everything into dist/:
#
#   ClipSync-VERSION.dmg              Mac installer: drag to Applications, plus an uninstaller
#   ClipSync-Setup-VERSION.exe        Windows installer, with uninstaller
#   clipsync_VERSION_amd64.deb        Ubuntu/Debian package
#   ClipSync.exe                      the Windows app without installer
#   cli/                              the command-line tool, for debugging
#
# Needs macOS with Xcode command line tools, Go, the Windows cross-compiler
# and NSIS (brew install mingw-w64 makensis), and Docker running for the
# Linux build. The version comes from the VERSION file.
set -eu
cd "$(dirname "$0")"
# Intermediate files go in build.noindex/: macOS does not index a folder named
# *.noindex, so the app bundles built there don't show up in Launchpad,
# Spotlight or "Open With" next to the installed copy.

VERSION=${VERSION:-$(cat VERSION)}
BUNDLE_ID=dev.clipsync.ClipSync
LDFLAGS="-s -w -X main.version=$VERSION"

rm -rf build.noindex/mac dist/ClipSync.app dist/ClipSync-mac.zip dist/ClipSync-*.dmg dist/ClipSync.exe dist/ClipSync-Setup-*.exe dist/clipsync_*.deb \
	dist/cli build.noindex/mac build.noindex/windows
mkdir -p dist/cli build.noindex/mac build.noindex/windows

echo "== icons"
swift tools/render-icons.swift assets/icon.svg build.noindex/icons icon 16 32 48 64 128 256 512 1024 >/dev/null
ICONSET=build.noindex/mac/ClipSync.iconset
mkdir -p "$ICONSET"
for s in 16 32 128 256 512; do
	cp "build.noindex/icons/icon_$s.png" "$ICONSET/icon_${s}x${s}.png"
	cp "build.noindex/icons/icon_$((s * 2)).png" "$ICONSET/icon_${s}x${s}@2x.png"
done
iconutil -c icns -o build.noindex/mac/ClipSync.icns "$ICONSET"

echo "== macOS app"
for arch in arm64 amd64; do
	CGO_ENABLED=1 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "$LDFLAGS" -o "build.noindex/mac/ClipSync-$arch" .
done
APP=build.noindex/mac/ClipSync.app
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
lipo -create -output "$APP/Contents/MacOS/ClipSync" build.noindex/mac/ClipSync-arm64 build.noindex/mac/ClipSync-amd64
cp build.noindex/mac/ClipSync.icns "$APP/Contents/Resources/ClipSync.icns"
cat >"$APP/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>ClipSync</string>
	<key>CFBundleDisplayName</key><string>ClipSync</string>
	<key>CFBundleIdentifier</key><string>$BUNDLE_ID</string>
	<key>CFBundleExecutable</key><string>ClipSync</string>
	<key>CFBundleIconFile</key><string>ClipSync</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>$VERSION</string>
	<key>CFBundleVersion</key><string>$VERSION</string>
	<key>LSMinimumSystemVersion</key><string>11.0</string>
	<key>LSUIElement</key><true/>
	<key>NSHighResolutionCapable</key><true/>
	<key>NSDesktopFolderUsageDescription</key><string>ClipSync reads the files you copy, to send them to your other computer.</string>
	<key>NSDocumentsFolderUsageDescription</key><string>ClipSync reads the files you copy, to send them to your other computer.</string>
	<key>NSDownloadsFolderUsageDescription</key><string>ClipSync reads the files you copy, to send them to your other computer.</string>
	<key>NSRemovableVolumesUsageDescription</key><string>ClipSync reads the files you copy, to send them to your other computer.</string>
	<key>NSNetworkVolumesUsageDescription</key><string>ClipSync reads the files you copy, to send them to your other computer.</string>
</dict>
</plist>
EOF
# Ad-hoc signature: required on Apple silicon. Not notarized, so a copy
# downloaded from elsewhere needs right-click > Open the first time.
codesign --force --deep --sign - "$APP"

echo "== macOS installer (DMG)"
UNAPP="build.noindex/mac/Uninstall ClipSync.app"
osacompile -o "$UNAPP" installer/uninstall-mac.applescript
cp installer/uninstall-mac.sh "$UNAPP/Contents/Resources/uninstall.sh"
cp build.noindex/mac/ClipSync.icns "$UNAPP/Contents/Resources/applet.icns"
rm -f "$UNAPP/Contents/Resources/Assets.car" # else its default script icon wins
plutil -remove CFBundleIconName "$UNAPP/Contents/Info.plist" 2>/dev/null || true
codesign --force --deep --sign - "$UNAPP"
STAGE=build.noindex/mac/dmg
mkdir -p "$STAGE"
cp -R "$APP" "$STAGE/"
cp -R "$UNAPP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"
hdiutil create -quiet -volname "ClipSync $VERSION" -srcfolder "$STAGE" -ov -format UDZO "dist/ClipSync-$VERSION.dmg"

echo "== Windows app"
# Icon, version info and manifest for the .exe, compiled into an object file
# that the Go linker picks up from the package directory.
go run ./tools/mkico build.noindex/windows/ClipSync.ico \
	build.noindex/icons/icon_16.png build.noindex/icons/icon_32.png build.noindex/icons/icon_64.png build.noindex/icons/icon_256.png
sed "s/@VERSION4@/$VERSION.0/" assets/windows.manifest >build.noindex/windows/ClipSync.manifest
V4=$(echo "$VERSION" | tr . ,),0
cat >build.noindex/windows/ClipSync.rc <<EOF
1 ICON "ClipSync.ico"
1 24 "ClipSync.manifest"
1 VERSIONINFO
FILEVERSION $V4
PRODUCTVERSION $V4
BEGIN
  BLOCK "StringFileInfo"
  BEGIN
    BLOCK "040904B0"
    BEGIN
      VALUE "FileDescription", "ClipSync"
      VALUE "ProductName", "ClipSync"
      VALUE "FileVersion", "$VERSION"
      VALUE "ProductVersion", "$VERSION"
      VALUE "OriginalFilename", "ClipSync.exe"
    END
  END
  BLOCK "VarFileInfo"
  BEGIN
    VALUE "Translation", 0x409, 1200
  END
END
EOF
(cd build.noindex/windows && x86_64-w64-mingw32-windres -i ClipSync.rc -O coff -o rsrc_windows_amd64.syso)
cp build.noindex/windows/rsrc_windows_amd64.syso ./rsrc_windows_amd64.syso
trap 'rm -f rsrc_windows_amd64.syso' EXIT
CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=x86_64-w64-mingw32-gcc \
	go build -trimpath -ldflags "$LDFLAGS -H windowsgui" -o dist/ClipSync.exe .

echo "== Windows installer"
makensis -V2 -DVERSION="$VERSION" -DEXE="$PWD/dist/ClipSync.exe" -DICON="$PWD/build.noindex/windows/ClipSync.ico" \
	-DOUTFILE="$PWD/dist/ClipSync-Setup-$VERSION.exe" installer/windows.nsi

echo "== command-line tool"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags nogui -trimpath -ldflags "$LDFLAGS" -o dist/cli/clipsync-windows-amd64.exe .
rm -f rsrc_windows_amd64.syso
for arch in arm64 amd64; do
	CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -tags nogui -trimpath -ldflags "$LDFLAGS" -o "build.noindex/mac/clipsync-$arch" .
done
lipo -create -output dist/cli/clipsync-mac build.noindex/mac/clipsync-arm64 build.noindex/mac/clipsync-amd64

echo "== Linux app and .deb (Docker: Ubuntu 22.04, amd64)"
docker info >/dev/null 2>&1 || { echo "Docker is not running: start Docker Desktop and try again." >&2; exit 1; }
docker build -q --platform linux/amd64 -t clipsync-linux-build installer/linux >/dev/null
docker run --rm --platform linux/amd64 -e VERSION="$VERSION" -v "$PWD:/src" -w /src \
	-v clipsync-gomod:/root/go/pkg/mod -v clipsync-gocache:/root/.cache/go-build \
	clipsync-linux-build installer/linux/build-deb.sh

# Forget the bundles built here, in case macOS registered them anyway.
LSREGISTER=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
for app in "$APP" "$UNAPP" "$STAGE/ClipSync.app" "$STAGE/Uninstall ClipSync.app"; do
	"$LSREGISTER" -u "$PWD/$app" 2>/dev/null || true
done

echo
ls -lh dist dist/cli
