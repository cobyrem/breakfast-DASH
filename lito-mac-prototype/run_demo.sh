#!/bin/bash
# Starts the LiTo image-to-3D web demo on http://localhost:8000 (Apple Silicon Mac).
# Usage: ./run_demo.sh [port] [checkpoint_path_or_url]
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO_DIR="$HERE/ml-lito"
PORT="${1:-8000}"
# Recommended checkpoint from the ml-lito README; downloaded once and cached under ml-lito/artifacts/.
CKPT="${2:-https://ml-site.cdn-apple.com/models/lito/lito_dit_rgba.ckpt}"

if [[ ! -d "$REPO_DIR" ]]; then
  echo "ml-lito not found. Run ./setup_mac.sh first." >&2
  exit 1
fi

export PATH="$HOME/.pixi/bin:$PATH"
cd "$REPO_DIR"

echo "Starting LiTo demo on http://localhost:$PORT (first run compiles the model; expect a few minutes)"
pixi run python demos/lito/fastapi_lito_demo.py --port "$PORT" --checkpoint_url "$CKPT"
