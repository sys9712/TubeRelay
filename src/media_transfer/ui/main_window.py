"""Main desktop application window combining all tabs and thread-safe queue signals."""

from __future__ import annotations

from PySide6.QtCore import Signal
from PySide6.QtGui import QCloseEvent
from PySide6.QtWidgets import QMainWindow, QStatusBar, QTabWidget

from media_transfer import APP_DISPLAY_NAME, __version__
from media_transfer.config import AppSettings, ConfigManager
from media_transfer.core.binary_resolver import find_ffmpeg
from media_transfer.core.queue_manager import TaskQueueManager
from media_transfer.core.youtube_auth import YouTubeAccountManager
from media_transfer.models import MediaTask
from media_transfer.ui.accounts_tab import AccountsTab
from media_transfer.ui.download_tab import DownloadTab
from media_transfer.ui.local_tools_tab import LocalToolsTab
from media_transfer.ui.settings_tab import SettingsTab


class MainWindow(QMainWindow):
    """Main standalone window (no local HTTP server required)."""

    task_updated_signal = Signal(object)  # MediaTask
    log_signal = Signal(str)

    def __init__(self, config_manager: ConfigManager | None = None) -> None:
        super().__init__()
        self.config_manager = config_manager or ConfigManager()
        self._settings: AppSettings = self.config_manager.load_settings()
        self.account_manager = YouTubeAccountManager(self.config_manager)

        self.task_updated_signal.connect(self._handle_task_updated)
        self.log_signal.connect(self._handle_log)

        self.queue_manager = TaskQueueManager(
            settings_provider=self.get_settings,
            account_manager=self.account_manager,
            on_task_updated=lambda task: self.task_updated_signal.emit(task),
            on_log=lambda msg: self.log_signal.emit(msg),
        )

        self.setWindowTitle(f"{APP_DISPLAY_NAME} v{__version__}")
        self.resize(1120, 800)
        self.setMinimumSize(900, 640)

        self._build_ui()
        self._update_status_bar()

    def get_settings(self) -> AppSettings:
        return self._settings

    def save_settings(self, settings: AppSettings) -> None:
        self._settings = settings
        self.config_manager.save_settings(settings)
        self._update_status_bar()

    def _build_ui(self) -> None:
        self.tabs = QTabWidget()

        self.download_tab = DownloadTab(
            settings_provider=self.get_settings,
            account_manager=self.account_manager,
            queue_manager=self.queue_manager,
        )
        self.local_tools_tab = LocalToolsTab(
            settings_provider=self.get_settings,
            account_manager=self.account_manager,
            queue_manager=self.queue_manager,
            on_task_submitted=lambda: self.tabs.setCurrentWidget(self.download_tab),
        )
        self.accounts_tab = AccountsTab(
            settings_provider=self.get_settings,
            save_settings_cb=self.save_settings,
            account_manager=self.account_manager,
        )
        self.settings_tab = SettingsTab(
            settings_provider=self.get_settings,
            save_settings_cb=self.save_settings,
        )

        self.accounts_tab.accounts_changed.connect(self._on_accounts_changed)
        self.settings_tab.settings_saved.connect(self._on_settings_saved)

        self.tabs.addTab(self.download_tab, "下載與轉存佇列")
        self.tabs.addTab(self.local_tools_tab, "本機轉檔 / 直接上傳 YouTube")
        self.tabs.addTab(self.accounts_tab, "YouTube 帳號管理")
        self.tabs.addTab(self.settings_tab, "設定")

        self.setCentralWidget(self.tabs)
        self.setStatusBar(QStatusBar())

    def _handle_task_updated(self, task: MediaTask) -> None:
        self.download_tab.update_task_row(task)

    def _handle_log(self, msg: str) -> None:
        self.download_tab.append_log(msg)

    def _on_accounts_changed(self) -> None:
        self.download_tab.refresh_accounts()
        self.local_tools_tab.refresh_accounts()
        self._update_status_bar()

    def _on_settings_saved(self, _settings: AppSettings) -> None:
        self.download_tab.sync_default_output_dir()
        self._update_status_bar()

    def _update_status_bar(self) -> None:
        ff = find_ffmpeg(self._settings.ffmpeg_path)
        ff_text = "FFmpeg: 就緒" if ff else "FFmpeg: 未偵測"
        acc_count = len(self.account_manager.list_accounts())
        self.statusBar().showMessage(
            f"純單機桌面模式（免架設伺服器）  |  {ff_text}  |  已綁定 YouTube 帳號：{acc_count} 個"
        )

    def closeEvent(self, event: QCloseEvent) -> None:
        self.queue_manager.shutdown()
        super().closeEvent(event)
