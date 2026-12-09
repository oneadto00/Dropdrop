#!/usr/bin/env bash
set -euo pipefail

BIN_PATH="${1:?Usage: $0 <binary-path> <version> <out-dir>}"
VERSION_RAW="${2#v}"
VERSION="${VERSION_RAW:-2.0.0}"
OUT_DIR="${3:-dist}"

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ICON_PNG="$ROOT_DIR/assets/icon/dropdrop-icon-512.png"

mkdir -p "$OUT_DIR"

# 1. Portable tar.gz archive
TAR_STAGE="$(mktemp -d)"
trap 'rm -rf "$TAR_STAGE"' EXIT
cp "$BIN_PATH" "$TAR_STAGE/dropdrop"
chmod 755 "$TAR_STAGE/dropdrop"
cp "$ICON_PNG" "$TAR_STAGE/dropdrop.png"
tar -czf "$OUT_DIR/Dropdrop-linux-amd64.tar.gz" -C "$TAR_STAGE" dropdrop dropdrop.png

# 2. Debian/Ubuntu .deb package
DEB_ROOT="$(mktemp -d)"
mkdir -p "$DEB_ROOT/DEBIAN" \
  "$DEB_ROOT/usr/bin" \
  "$DEB_ROOT/usr/share/applications" \
  "$DEB_ROOT/usr/share/icons/hicolor/512x512/apps"

cp "$BIN_PATH" "$DEB_ROOT/usr/bin/dropdrop"
chmod 755 "$DEB_ROOT/usr/bin/dropdrop"
cp "$ICON_PNG" "$DEB_ROOT/usr/share/icons/hicolor/512x512/apps/dropdrop.png"

cat > "$DEB_ROOT/usr/share/applications/dropdrop.desktop" <<'EOF'
[Desktop Entry]
Name=Dropdrop
Comment=Zero-knowledge LAN encrypted file & targeted clipboard transfer
Exec=/usr/bin/dropdrop
Icon=dropdrop
Terminal=false
Type=Application
Categories=Network;Utility;
EOF

cat > "$DEB_ROOT/DEBIAN/control" <<EOF
Package: dropdrop
Version: ${VERSION}
Section: net
Priority: optional
Architecture: amd64
Depends: libgtk-3-0, libwebkit2gtk-4.1-0 | libwebkit2gtk-4.0-37
Maintainer: Dropdrop <https://github.com/oneadto00/Dropdrop>
Description: Zero-knowledge LAN encrypted file & targeted clipboard transfer
 Lightweight pure-Go + native WebView LAN transfer app.
EOF

dpkg-deb --build --root-owner-group "$DEB_ROOT" "$OUT_DIR/Dropdrop-linux-amd64.deb"
rm -rf "$DEB_ROOT"
echo "Packaged $OUT_DIR/Dropdrop-linux-amd64.deb and $OUT_DIR/Dropdrop-linux-amd64.tar.gz"
