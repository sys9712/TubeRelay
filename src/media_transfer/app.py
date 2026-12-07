"""Application entry point for TubeRelay｜影流轉 (Linux / macOS / Windows 11)."""

from __future__ import annotations

import platform
import shutil
import subprocess
import sys
import traceback
from pathlib import Path

from platformdirs import user_config_dir

from media_transfer import APP_DISPLAY_NAME, APP_NAME


def _write_crash_log(error_text: str) -> Path:
    cfg_dir = Path(user_config_dir(APP_NAME))
    cfg_dir.mkdir(parents=True, exist_ok=True)
    log_path = cfg_dir / "crash.log"
    log_path.write_text(error_text, encoding="utf-8")
    return log_path


def _show_fatal_dialog(message: str) -> None:
    """Display a visible error dialog even if Qt/PySide6 failed to initialize."""
    if platform.system() == "Linux":
        if shutil.which("zenity"):
            subprocess.Popen(["zenity", "--error", "--title", APP_DISPLAY_NAME, "--text", message])
            return
        if shutil.which("kdialog"):
            subprocess.Popen(["kdialog", "--error", message, "--title", APP_DISPLAY_NAME])
            return
        if shutil.which("xmessage"):
            subprocess.Popen(["xmessage", "-center", message])
            return
    sys.stderr.write(f"[{APP_NAME}] Fatal startup error:\n{message}\n")


def _resolve_icon_path() -> Path | None:
    candidates: list[Path] = []
    meipass = getattr(sys, "_MEIPASS", None)
    if meipass:
        candidates.append(Path(meipass) / "assets" / "icon.png")
        candidates.append(Path(meipass) / "media_transfer" / "assets" / "icon.png")
    pkg_dir = Path(__file__).resolve().parent
    candidates.append(pkg_dir / "assets" / "icon.png")
    candidates.append(pkg_dir.parent.parent / "assets" / "icon.png")
    for path in candidates:
        if path.is_file():
            return path
    return None


def main() -> int:
    try:
        from PySide6.QtGui import QIcon
        from PySide6.QtWidgets import QApplication

        from media_transfer.ui.main_window import MainWindow
        from media_transfer.ui.styles import DARK_STYLESHEET

        app = QApplication(sys.argv)
        app.setApplicationName(APP_NAME)
        app.setApplicationDisplayName(APP_DISPLAY_NAME)
        app.setStyle("Fusion")
        app.setStyleSheet(DARK_STYLESHEET)

        icon_path = _resolve_icon_path()
        if icon_path:
            app.setWindowIcon(QIcon(str(icon_path)))

        window = MainWindow()
        if icon_path:
            window.setWindowIcon(QIcon(str(icon_path)))
        window.show()
        return app.exec()
    except Exception:
        tb = traceback.format_exc()
        log_path = _write_crash_log(tb)
        _show_fatal_dialog(
            f"TubeRelay｜影流轉 啟動失敗。\n\n"
            f"詳細錯誤已記錄於：\n{log_path}\n\n"
            f"若為 Linux Mint / Ubuntu，請確認已安裝系統套件：\n"
            f"sudo apt install libxcb-cursor0 ffmpeg"
        )
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
