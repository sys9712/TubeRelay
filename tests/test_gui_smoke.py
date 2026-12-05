"""Offscreen GUI smoke test verifying MainWindow and all 4 tabs initialize cleanly."""

import os
from pathlib import Path

from PySide6.QtWidgets import QApplication

from media_transfer.config import ConfigManager
from media_transfer.ui.main_window import MainWindow


def test_main_window_offscreen_smoke(tmp_path: Path) -> None:
    os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
    app = QApplication.instance() or QApplication([])

    cfg = ConfigManager(base_dir=tmp_path)
    win = MainWindow(config_manager=cfg)
    assert win.tabs.count() == 4
    win.download_tab.refresh_accounts()
    win.local_tools_tab.refresh_accounts()
    win.accounts_tab.refresh_table()
    win.close()
    app.processEvents()
