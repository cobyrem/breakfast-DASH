#!/usr/bin/env bash
# Builds spot and installs it to ~/.local/bin (or $BIN_DIR).
# Uses the Go already installed, or downloads Go into ~/.local/go-toolchain.
set -euo pipefail
cd "$(dirname "$0")"

BIN_DIR="${BIN_DIR:-$HOME/.local/bin}"
GO_VERSION="1.24.7"
GO="$(command -v go || true)"

if [ -z "$GO" ]; then
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    armv6l|armv7l) arch=armv6l ;;   # older/32-bit Raspberry Pi OS (Go's armv6l build runs on both)
    *) echo "Unsupported CPU: $(uname -m)" >&2; exit 1 ;;
  esac
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  toolchain="$HOME/.local/go-toolchain"
  if [ ! -x "$toolchain/go/bin/go" ]; then
    echo "Downloading Go $GO_VERSION..."
    mkdir -p "$toolchain"
    curl -fsSL "https://go.dev/dl/go${GO_VERSION}.${os}-${arch}.tar.gz" | tar -xz -C "$toolchain"
  fi
  GO="$toolchain/go/bin/go"
fi

mkdir -p "$BIN_DIR"
CGO_ENABLED=0 "$GO" build -trimpath -ldflags="-s -w" -o "$BIN_DIR/spot" .
echo "Installed $BIN_DIR/spot"
case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "Note: $BIN_DIR is not on PATH; use the full path $BIN_DIR/spot" ;;
esac
