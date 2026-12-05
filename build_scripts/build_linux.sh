#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> Building TubeRelay (影流轉) for Linux..."
pyinstaller \
  --noconfirm \
  --clean \
  --windowed \
  --onedir \
  --name "TubeRelay" \
  --icon "assets/icon.png" \
  --add-data "assets/icon.png:assets" \
  --paths "src" \
  --collect-submodules "yt_dlp" \
  --collect-submodules "playwright" \
  --collect-data "playwright" \
  --collect-data "googleapiclient" \
  "src/media_transfer/app.py"

echo "==> Done! Output bundle: $ROOT_DIR/dist/TubeRelay/"
