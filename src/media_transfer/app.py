"""Application entry point for TubeRelay｜影流轉 (Linux / macOS / Windows 11)."""

from __future__ import annotations

import sys
from pathlib import Path

from PySide6.QtGui import QIcon
from PySide6.QtWidgets import QApplication

from media_transfer import APP_DISPLAY_NAME, APP_NAME
from media_transfer.ui.main_window import MainWindow
from media_transfer.ui.styles import DARK_STYLESHEET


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


if __name__ == "__main__":
    raise SystemExit(main())
