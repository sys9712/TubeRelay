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


def test_extract_multiple_urls() -> None:
    from media_transfer.ui.download_tab import extract_urls

    raw = (
        "# comment line https://ignored.example.com\n"
        "https://www.youtube.com/watch?v=111 https://www.bilibili.com/video/BV123,\n"
        "https://x.com/user/status/999https://youtu.be/222\n"
        "https://www.youtube.com/watch?v=111\n"
    )
    urls = extract_urls(raw)
    assert urls == [
        "https://www.youtube.com/watch?v=111",
        "https://www.bilibili.com/video/BV123",
        "https://x.com/user/status/999",
        "https://youtu.be/222",
    ]
