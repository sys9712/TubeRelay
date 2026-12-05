#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> Building TubeRelay.app (影流轉) for macOS..."
pyinstaller \
  --noconfirm \
  --clean \
  --windowed \
  --onedir \
  --name "TubeRelay" \
  --icon "assets/icon.icns" \
  --add-data "assets/icon.png:assets" \
  --osx-bundle-identifier "com.tuberelay.desktop" \
  --paths "src" \
  --collect-submodules "yt_dlp" \
  --collect-submodules "playwright" \
  --collect-data "playwright" \
  --collect-data "googleapiclient" \
  "src/media_transfer/app.py"

echo "==> Done! Output app: $ROOT_DIR/dist/TubeRelay.app"
