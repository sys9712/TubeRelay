#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> Building TubeRelay (影流轉) for Linux..."

# Collect Qt6 XCB runtime shared libraries so Linux Mint / Ubuntu work out of the box
# even when libxcb-cursor0 is not pre-installed on the user's machine.
EXTRA_BINARIES=()
XCB_LIBS=(
  "libxcb-cursor.so.0"
  "libxcb-icccm.so.4"
  "libxcb-image.so.0"
  "libxcb-keysyms.so.1"
  "libxcb-render-util.so.0"
  "libxcb-util.so.1"
  "libxcb-xinerama.so.0"
  "libxkbcommon-x11.so.0"
)
for lib in "${XCB_LIBS[@]}"; do
  lib_path="$(ldconfig -p 2>/dev/null | awk -v name="$lib" '$1 == name {print $NF; exit}')"
  if [[ -n "$lib_path" && -f "$lib_path" ]]; then
    echo "    Bundling $lib -> $lib_path"
    EXTRA_BINARIES+=(--add-binary "${lib_path}:.")
  fi
done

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
  "${EXTRA_BINARIES[@]}" \
  "src/media_transfer/app.py"

# Add a user-friendly launcher script that surfaces any startup error via zenity/kdialog
cat <<'LAUNCHER' > "$ROOT_DIR/dist/TubeRelay/TubeRelay.sh"
#!/usr/bin/env bash
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LOG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/TubeRelay"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/startup.log"

export LD_LIBRARY_PATH="$DIR/_internal:${LD_LIBRARY_PATH:-}"

"$DIR/TubeRelay" "$@" 2>"$LOG_FILE"
STATUS=$?
if [[ $STATUS -ne 0 ]]; then
  ERR_MSG="$(tail -n 15 "$LOG_FILE" 2>/dev/null || true)"
  FULL_MSG="TubeRelay 無法啟動 (exit code: $STATUS)\n\n錯誤訊息：\n$ERR_MSG\n\n若在 Linux Mint / Ubuntu 缺少系統套件，請執行：\nsudo apt update && sudo apt install -y libxcb-cursor0 libegl1 ffmpeg"
  if command -v zenity >/dev/null 2>&1; then
    zenity --error --title="TubeRelay｜影流轉 啟動失敗" --text="$FULL_MSG" --width=520
  elif command -v kdialog >/dev/null 2>&1; then
    kdialog --error "$FULL_MSG" --title "TubeRelay｜影流轉 啟動失敗"
  else
    printf "%b\n" "$FULL_MSG" >&2
  fi
fi
exit $STATUS
LAUNCHER
chmod +x "$ROOT_DIR/dist/TubeRelay/TubeRelay.sh"

echo "==> Done! Output bundle: $ROOT_DIR/dist/TubeRelay/"
