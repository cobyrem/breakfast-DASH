#!/bin/bash
# One-time setup for the LiTo image-to-3D prototype on an Apple Silicon Mac.
# Clones Apple's ml-lito repo, then runs its own Mac environment script (pixi + MLX).
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO_DIR="$HERE/ml-lito"

if [[ "$(uname -s)" != "Darwin" || "$(uname -m)" != "arm64" ]]; then
  echo "This prototype needs macOS on Apple Silicon (M-series). Detected: $(uname -s) $(uname -m)." >&2
  exit 1
fi

if [[ ! -d "$REPO_DIR" ]]; then
  git clone --recurse-submodules https://github.com/apple/ml-lito.git "$REPO_DIR"
else
  echo "ml-lito already cloned at $REPO_DIR"
fi

cd "$REPO_DIR"
bash env/setup_mac.sh

echo
echo "Setup finished. Start the demo with: $HERE/run_demo.sh"
