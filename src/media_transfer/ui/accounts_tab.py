"""Multi-account YouTube management tab supporting both Browser Studio (no API) and Official OAuth API."""

from __future__ import annotations

from typing import Callable

from PySide6.QtCore import Qt, QThread, Signal
from PySide6.QtWidgets import (
    QAbstractItemView,
    QFileDialog,
    QGroupBox,
    QHBoxLayout,
    QHeaderView,
    QInputDialog,
    QLabel,
    QLineEdit,
    QMessageBox,
    QPushButton,
    QTableWidget,
    QTableWidgetItem,
    QVBoxLayout,
    QWidget,
)

from media_transfer.config import AppSettings
from media_transfer.core.youtube_auth import YouTubeAccountManager
from media_transfer.models import YouTubeAccount


class _AuthWorker(QThread):
    succeeded = Signal(object)  # YouTubeAccount
    failed = Signal(str)

    def __init__(
        self,
        account_manager: YouTubeAccountManager,
        mode: str,
        client_secrets_path: str = "",
        configured_browser: str = "",
        custom_label: str = "",
        existing_account_id: str = "",
    ) -> None:
        super().__init__()
        self._account_manager = account_manager
        self._mode = mode
        self._client_secrets_path = client_secrets_path
        self._configured_browser = configured_browser
        self._custom_label = custom_label
        self._existing_account_id = existing_account_id

    def run(self) -> None:
        try:
            if self._mode == "browser":
                acc = self._account_manager.authorize_browser_account(
                    custom_label=self._custom_label,
                    existing_account_id=self._existing_account_id,
                    configured_browser=self._configured_browser,
                )
            else:
                acc = self._account_manager.authorize_account(
                    client_secrets_path=self._client_secrets_path,
                    custom_label=self._custom_label,
                    existing_account_id=self._existing_account_id,
                )
            self.succeeded.emit(acc)
        except Exception as exc:
            self.failed.emit(str(exc))


class AccountsTab(QWidget):
    """Manage multiple YouTube accounts using either Browser Studio login (no API) or Official OAuth API."""

    accounts_changed = Signal()

    def __init__(
        self,
        settings_provider: Callable[[], AppSettings],
        save_settings_cb: Callable[[AppSettings], None],
        account_manager: YouTubeAccountManager,
        parent: QWidget | None = None,
    ) -> None:
        super().__init__(parent)
        self._settings_provider = settings_provider
        self._save_settings_cb = save_settings_cb
        self._account_manager = account_manager
        self._auth_worker: _AuthWorker | None = None

        self._build_ui()
        self.refresh_table()

    def _build_ui(self) -> None:
        layout = QVBoxLayout(self)
        layout.setSpacing(14)
        layout.setContentsMargins(14, 14, 14, 14)

        # --- Accounts List (Primary) ---
        acc_group = QGroupBox("YouTube 帳號管理（支援「免 Google Cloud 瀏覽器模式」與「官方 API 模式」多帳號切換）")
        acc_layout = QVBoxLayout(acc_group)

        mode_hint = QLabel(
            "• 瀏覽器登入（推薦、免申請 API）：直接開啟本機 Chrome/Edge 登入 YouTube Studio，無每日 6 支影片配額限制，可直接設公開/不公開。\n"
            "• 官方 API 登入（選用）：需於下方匯入免費 Google Cloud client_secrets.json，背景純 API 續傳不開瀏覽器。"
        )
        mode_hint.setWordWrap(True)
        acc_layout.addWidget(mode_hint)

        toolbar = QHBoxLayout()
        self.add_browser_btn = QPushButton("＋ 瀏覽器登入（免 Google Cloud）")
        self.add_browser_btn.setObjectName("primaryButton")
        self.add_browser_btn.clicked.connect(self._add_browser_account)
        toolbar.addWidget(self.add_browser_btn)

        self.add_api_btn = QPushButton("＋ 官方 API 授權登入")
        self.add_api_btn.clicked.connect(self._add_api_account)
        toolbar.addWidget(self.add_api_btn)

        reauth_btn = QPushButton("重新登入選取帳號")
        reauth_btn.clicked.connect(self._reauth_selected)
        toolbar.addWidget(reauth_btn)

        default_btn = QPushButton("設為預設")
        default_btn.clicked.connect(self._set_default_selected)
        toolbar.addWidget(default_btn)

        rename_btn = QPushButton("修改標籤")
        rename_btn.clicked.connect(self._rename_selected)
        toolbar.addWidget(rename_btn)

        remove_btn = QPushButton("移除")
        remove_btn.setObjectName("dangerButton")
        remove_btn.clicked.connect(self._remove_selected)
        toolbar.addWidget(remove_btn)

        toolbar.addStretch(1)
        acc_layout.addLayout(toolbar)

        self.table = QTableWidget(0, 6)
        self.table.setHorizontalHeaderLabels(
            ["驗證模式", "備註標籤", "YouTube 頻道名稱", "Channel ID", "預設", "登入狀態"]
        )
        self.table.setSelectionBehavior(QAbstractItemView.SelectionBehavior.SelectRows)
        self.table.setSelectionMode(QAbstractItemView.SelectionMode.SingleSelection)
        self.table.setEditTriggers(QAbstractItemView.EditTrigger.NoEditTriggers)
        self.table.verticalHeader().setVisible(False)

        header = self.table.horizontalHeader()
        header.setSectionResizeMode(0, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(1, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(2, QHeaderView.ResizeMode.Stretch)
        header.setSectionResizeMode(3, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(4, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(5, QHeaderView.ResizeMode.ResizeToContents)

        acc_layout.addWidget(self.table)
        layout.addWidget(acc_group, stretch=1)

        # --- Optional OAuth Client Secrets ---
        secrets_group = QGroupBox("選用：官方 API 模式憑證 (client_secrets.json) — 若只用「瀏覽器登入」可完全略過")
        secrets_layout = QVBoxLayout(secrets_group)

        row = QHBoxLayout()
        self.secrets_edit = QLineEdit(self._settings_provider().client_secrets_path)
        self.secrets_edit.setPlaceholderText("選填：從 Google Cloud Console 下載的 Desktop OAuth client_secrets.json...")
        row.addWidget(self.secrets_edit, stretch=1)

        browse_btn = QPushButton("匯入 client_secrets.json")
        browse_btn.clicked.connect(self._pick_client_secrets)
        row.addWidget(browse_btn)
        secrets_layout.addLayout(row)

        layout.addWidget(secrets_group)

    def _pick_client_secrets(self) -> None:
        path, _ = QFileDialog.getOpenFileName(
            self,
            "選擇 Google OAuth client_secrets.json",
            "",
            "JSON 憑證檔 (*.json);;所有檔案 (*)",
        )
        if path:
            self.secrets_edit.setText(path)
            settings = self._settings_provider()
            settings.client_secrets_path = path
            self._save_settings_cb(settings)

    def refresh_table(self) -> None:
        accounts = self._account_manager.list_accounts()
        self.table.setRowCount(0)
        for row, acc in enumerate(accounts):
            self.table.insertRow(row)

            mode_item = QTableWidgetItem(acc.mode_enum.label)
            mode_item.setData(Qt.ItemDataRole.UserRole, acc.account_id)
            mode_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)
            self.table.setItem(row, 0, mode_item)

            self.table.setItem(row, 1, QTableWidgetItem(acc.custom_label or "—"))
            self.table.setItem(row, 2, QTableWidgetItem(acc.channel_title))
            self.table.setItem(row, 3, QTableWidgetItem(acc.channel_id or "—"))

            def_item = QTableWidgetItem("★ 預設" if acc.is_default else "")
            def_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)
            self.table.setItem(row, 4, def_item)

            ready = self._account_manager.has_valid_token_file(acc)
            status_text = "已就緒" if ready else "需重新登入"
            status_item = QTableWidgetItem(status_text)
            status_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)
            self.table.setItem(row, 5, status_item)

    def _selected_account_id(self) -> str:
        row = self.table.currentRow()
        if row < 0:
            return ""
        item = self.table.item(row, 0)
        return item.data(Qt.ItemDataRole.UserRole) if item else ""

    def _set_auth_buttons_busy(self, busy: bool) -> None:
        self.add_browser_btn.setEnabled(not busy)
        self.add_api_btn.setEnabled(not busy)
        self.add_browser_btn.setText(
            "登入中（進入 Studio 後自動儲存，或登入後關閉視窗）..."
            if busy
            else "＋ 瀏覽器登入（免 Google Cloud）"
        )

    def _start_auth(self, mode: str, custom_label: str = "", existing_account_id: str = "") -> None:
        if mode == "api":
            secrets_path = self.secrets_edit.text().strip()
            if not secrets_path:
                QMessageBox.warning(
                    self,
                    "尚未匯入憑證",
                    "使用「官方 API」模式需先在下方匯入 client_secrets.json。\n"
                    "若不想申請 Google Cloud，請改點「＋ 瀏覽器登入（免 Google Cloud）」。",
                )
                return
        else:
            secrets_path = ""

        if self._auth_worker and self._auth_worker.isRunning():
            QMessageBox.information(self, "登入進行中", "請先完成目前瀏覽器視窗中的登入流程。")
            return

        self._set_auth_buttons_busy(True)
        settings = self._settings_provider()

        self._auth_worker = _AuthWorker(
            account_manager=self._account_manager,
            mode=mode,
            client_secrets_path=secrets_path,
            configured_browser=settings.browser_executable_path,
            custom_label=custom_label,
            existing_account_id=existing_account_id,
        )
        self._auth_worker.succeeded.connect(self._on_auth_success)
        self._auth_worker.failed.connect(self._on_auth_failed)
        self._auth_worker.start()

    def _on_auth_success(self, account: YouTubeAccount) -> None:
        self._set_auth_buttons_busy(False)
        self.refresh_table()
        self.accounts_changed.emit()
        QMessageBox.information(
            self,
            "登入成功",
            f"已成功綁定 YouTube 頻道：{account.display_name}",
        )

    def _on_auth_failed(self, error_msg: str) -> None:
        self._set_auth_buttons_busy(False)
        QMessageBox.critical(self, "登入失敗", error_msg)

    def _add_browser_account(self) -> None:
        label, ok = QInputDialog.getText(
            self,
            "瀏覽器登入 YouTube 帳號（免 Google Cloud）",
            "請輸入方便辨識的備註標籤（選填，例如：主頻道、備份帳號）：\n"
            "按下確定後會自動開啟瀏覽器前往 YouTube Studio，請登入目標帳號並選擇頻道。",
        )
        if not ok:
            return
        self._start_auth(mode="browser", custom_label=label.strip())

    def _add_api_account(self) -> None:
        label, ok = QInputDialog.getText(
            self,
            "官方 API 授權 YouTube 帳號",
            "請輸入方便辨識的備註標籤（選填，例如：主頻道、備份帳號）：",
        )
        if not ok:
            return
        self._start_auth(mode="api", custom_label=label.strip())

    def _reauth_selected(self) -> None:
        acc_id = self._selected_account_id()
        if not acc_id:
            QMessageBox.information(self, "提示", "請先從表格中選取一個帳號。")
            return
        acc = self._account_manager.get_account(acc_id)
        mode = acc.auth_mode if acc else "browser"
        self._start_auth(mode=mode, existing_account_id=acc_id)

    def _set_default_selected(self) -> None:
        acc_id = self._selected_account_id()
        if not acc_id:
            QMessageBox.information(self, "提示", "請先從表格中選取一個帳號。")
            return
        self._account_manager.set_default_account(acc_id)
        self.refresh_table()
        self.accounts_changed.emit()

    def _rename_selected(self) -> None:
        acc_id = self._selected_account_id()
        if not acc_id:
            QMessageBox.information(self, "提示", "請先從表格中選取一個帳號。")
            return
        acc = self._account_manager.get_account(acc_id)
        current = acc.custom_label if acc else ""
        new_label, ok = QInputDialog.getText(self, "修改備註標籤", "新的備註標籤：", text=current)
        if ok:
            self._account_manager.rename_account(acc_id, new_label)
            self.refresh_table()
            self.accounts_changed.emit()

    def _remove_selected(self) -> None:
        acc_id = self._selected_account_id()
        if not acc_id:
            QMessageBox.information(self, "提示", "請先從表格中選取一個帳號。")
            return
        reply = QMessageBox.question(
            self,
            "確認移除",
            "確定要移除此 YouTube 帳號與本機登入資料嗎？",
            QMessageBox.StandardButton.Yes | QMessageBox.StandardButton.No,
        )
        if reply == QMessageBox.StandardButton.Yes:
            self._account_manager.remove_account(acc_id)
            self.refresh_table()
            self.accounts_changed.emit()
