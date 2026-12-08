#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TARGET="${1:-all}"

ensure_gomobile() {
  if ! command -v gomobile >/dev/null 2>&1; then
    echo "gomobile not found. Install with:"
    echo "  go install golang.org/x/mobile/cmd/gomobile@latest && gomobile init"
    exit 1
  fi
}

build_android() {
  ensure_gomobile
  mkdir -p "$ROOT_DIR/apps/android/app/libs"
  (
    cd "$ROOT_DIR/core"
    gomobile bind -v -target=android -androidapi 26 \
      -o "$ROOT_DIR/apps/android/app/libs/dropdropcore.aar" \
      ./mobile
  )
  echo "Built apps/android/app/libs/dropdropcore.aar"
}

build_apple() {
  ensure_gomobile
  (
    cd "$ROOT_DIR/core"
    gomobile bind -v -target=ios,iossimulator,macos \
      -o "$ROOT_DIR/apps/apple/DropdropCore.xcframework" \
      ./mobile
  )
  echo "Built apps/apple/DropdropCore.xcframework"
}

case "$TARGET" in
  android) build_android ;;
  apple) build_apple ;;
  all)
    build_android
    build_apple
    ;;
  *)
    echo "Usage: $0 [android|apple|all]"
    exit 2
    ;;
esac
