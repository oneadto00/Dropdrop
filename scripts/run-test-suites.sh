#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SUITE="${1:-all}"

GO_BIN="${GO_BIN:-$(command -v go || echo /opt/homebrew/bin/go)}"

run_ui() {
  echo "==> [suite/ui] Typecheck, Vitest, Build & 3-Shell Asset Sync"
  npm --prefix "$ROOT_DIR/ui" run typecheck
  npm --prefix "$ROOT_DIR/ui" run test
  npm --prefix "$ROOT_DIR/ui" run build
  node "$ROOT_DIR/scripts/sync-ui.mjs"
}

run_unit() {
  echo "==> [suite/unit] Go Core vet + race unit tests + Desktop shell tests"
  "$GO_BIN" -C "$ROOT_DIR/core" vet ./...
  "$GO_BIN" -C "$ROOT_DIR/core" test -race -cover ./...
  "$GO_BIN" -C "$ROOT_DIR/apps/desktop" test -race -cover ./...
}

run_crypto() {
  echo "==> [suite/crypto] Adversarial E2EE & Domain Separation Suite"
  "$GO_BIN" -C "$ROOT_DIR/tests" test -race -v ./suites/crypto
}

run_spool() {
  echo "==> [suite/spool] 2-Minute TTL & Atomic Burn Lifecycle Suite"
  "$GO_BIN" -C "$ROOT_DIR/tests" test -race -v ./suites/spool
}

run_cluster() {
  echo "==> [suite/cluster] 5-OS LAN Auto-Discovery & E2E Transfer Suite"
  "$GO_BIN" -C "$ROOT_DIR/tests" test -race -v ./suites/cluster
}

run_bridge() {
  echo "==> [suite/bridge] Cross-Shell Bridge Contract & UI Asset Hash Suite"
  "$GO_BIN" -C "$ROOT_DIR/tests" test -race -v ./suites/bridge
}

run_clipboard() {
  echo "==> [suite/clipboard] 5-OS Strict Unicast & Zero-Retention Clipboard Suite"
  "$GO_BIN" -C "$ROOT_DIR/tests" test -race -v ./suites/clipboard
}

run_apple() {
  if [[ "$(uname -s)" != "Darwin" ]]; then
    echo "==> [suite/apple] Skipped (requires macOS)"
    return 0
  fi
  echo "==> [suite/apple] Apple Swift Shell Self-Test"
  swift run --package-path "$ROOT_DIR/apps/apple" DropdropAppleSelfTest
}

case "$SUITE" in
  ui) run_ui ;;
  unit) run_unit ;;
  crypto) run_crypto ;;
  spool) run_spool ;;
  cluster) run_cluster ;;
  bridge) run_bridge ;;
  clipboard) run_clipboard ;;
  apple) run_apple ;;
  all)
    run_ui
    run_unit
    run_crypto
    run_spool
    run_cluster
    run_bridge
    run_clipboard
    run_apple
    echo "✅ All Dropdrop V2 test suites passed."
    ;;
  *)
    echo "Usage: $0 [all|ui|unit|crypto|spool|cluster|bridge|clipboard|apple]"
    exit 2
    ;;
esac
