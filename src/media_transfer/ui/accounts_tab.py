"""Multi-account YouTube OAuth 2.0 management tab."""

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


class _OAuthWorker(QThread):
    succeeded = Signal(object)  # YouTubeAccount
    failed = Signal(str)

    def __init__(
        self,
        account_manager: YouTubeAccountManager,
        client_secrets_path: str,
        custom_label: str = "",
        existing_account_id: str = "",
    ) -> None:
        super().__init__()
        self._account_manager = account_manager
        self._client_secrets_path = client_secrets_path
        self._custom_label = custom_label
        self._existing_account_id = existing_account_id

    def run(self) -> None:
        try:
            acc = self._account_manager.authorize_account(
                client_secrets_path=self._client_secrets_path,
                custom_label=self._custom_label,
                existing_account_id=self._existing_account_id,
            )
            self.succeeded.emit(acc)
        except Exception as exc:
            self.failed.emit(str(exc))


class AccountsTab(QWidget):
    """Manage multiple YouTube accounts and local OAuth client_secrets.json."""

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
        self._oauth_worker: _OAuthWorker | None = None

        self._build_ui()
        self.refresh_table()

    def _build_ui(self) -> None:
        layout = QVBoxLayout(self)
        layout.setSpacing(14)
        layout.setContentsMargins(14, 14, 14, 14)

        # --- OAuth Client Secrets ---
        secrets_group = QGroupBox("步驟 1：匯入 Google Desktop OAuth 憑證 (client_secrets.json)")
        secrets_layout = QVBoxLayout(secrets_group)

        hint = QLabel(
            "本軟體為純單機版（不架設後端伺服器）。請至 Google Cloud Console 啟用「YouTube Data API v3」，"
            "建立「電腦版應用程式 (Desktop app)」OAuth 用戶端並下載 JSON 檔匯入於此。"
        )
        hint.setWordWrap(True)
        secrets_layout.addWidget(hint)

        row = QHBoxLayout()
        self.secrets_edit = QLineEdit(self._settings_provider().client_secrets_path)
        self.secrets_edit.setPlaceholderText("尚未選擇 client_secrets.json...")
        row.addWidget(self.secrets_edit, stretch=1)

        browse_btn = QPushButton("匯入 client_secrets.json")
        browse_btn.clicked.connect(self._pick_client_secrets)
        row.addWidget(browse_btn)
        secrets_layout.addLayout(row)

        layout.addWidget(secrets_group)

        # --- Accounts List ---
        acc_group = QGroupBox("步驟 2：管理已授權的 YouTube 帳號（支援多帳號切換上傳）")
        acc_layout = QVBoxLayout(acc_group)

        toolbar = QHBoxLayout()
        self.add_btn = QPushButton("＋ 新增 / 登入 YouTube 帳號")
        self.add_btn.setObjectName("primaryButton")
        self.add_btn.clicked.connect(self._add_account)
        toolbar.addWidget(self.add_btn)

        reauth_btn = QPushButton("重新授權選取帳號")
        reauth_btn.clicked.connect(self._reauth_selected)
        toolbar.addWidget(reauth_btn)

        default_btn = QPushButton("設為預設帳號")
        default_btn.clicked.connect(self._set_default_selected)
        toolbar.addWidget(default_btn)

        rename_btn = QPushButton("修改備註標籤")
        rename_btn.clicked.connect(self._rename_selected)
        toolbar.addWidget(rename_btn)

        remove_btn = QPushButton("移除帳號")
        remove_btn.setObjectName("dangerButton")
        remove_btn.clicked.connect(self._remove_selected)
        toolbar.addWidget(remove_btn)

        toolbar.addStretch(1)
        acc_layout.addLayout(toolbar)

        self.table = QTableWidget(0, 5)
        self.table.setHorizontalHeaderLabels(
            ["備註標籤", "YouTube 頻道名稱", "Channel ID", "預設", "授權狀態"]
        )
        self.table.setSelectionBehavior(QAbstractItemView.SelectionBehavior.SelectRows)
        self.table.setSelectionMode(QAbstractItemView.SelectionMode.SingleSelection)
        self.table.setEditTriggers(QAbstractItemView.EditTrigger.NoEditTriggers)
        self.table.verticalHeader().setVisible(False)

        header = self.table.horizontalHeader()
        header.setSectionResizeMode(0, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(1, QHeaderView.ResizeMode.Stretch)
        header.setSectionResizeMode(2, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(3, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(4, QHeaderView.ResizeMode.ResizeToContents)

        acc_layout.addWidget(self.table)
        layout.addWidget(acc_group, stretch=1)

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
            label_item = QTableWidgetItem(acc.custom_label or "—")
            label_item.setData(Qt.ItemDataRole.UserRole, acc.account_id)
            self.table.setItem(row, 0, label_item)
            self.table.setItem(row, 1, QTableWidgetItem(acc.channel_title))
            self.table.setItem(row, 2, QTableWidgetItem(acc.channel_id or "—"))

            def_item = QTableWidgetItem("★ 預設" if acc.is_default else "")
            def_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)
            self.table.setItem(row, 3, def_item)

            has_token = self._account_manager.has_valid_token_file(acc)
            status_item = QTableWidgetItem("已授權" if has_token else "缺少 Token")
            status_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)
            self.table.setItem(row, 4, status_item)

    def _selected_account_id(self) -> str:
        row = self.table.currentRow()
        if row < 0:
            return ""
        item = self.table.item(row, 0)
        return item.data(Qt.ItemDataRole.UserRole) if item else ""

    def _start_oauth(self, custom_label: str = "", existing_account_id: str = "") -> None:
        secrets_path = self.secrets_edit.text().strip()
        if not secrets_path:
            QMessageBox.warning(
                self,
                "尚未匯入憑證",
                "請先在上方選擇 Google Cloud Console 下載的 client_secrets.json 憑證檔。",
            )
            return
        if self._oauth_worker and self._oauth_worker.isRunning():
            QMessageBox.information(self, "授權進行中", "請先完成目前瀏覽器視窗中的 Google 授權。")
            return

        self.add_btn.setEnabled(False)
        self.add_btn.setText("等待瀏覽器完成授權...")

        self._oauth_worker = _OAuthWorker(
            account_manager=self._account_manager,
            client_secrets_path=secrets_path,
            custom_label=custom_label,
            existing_account_id=existing_account_id,
        )
        self._oauth_worker.succeeded.connect(self._on_oauth_success)
        self._oauth_worker.failed.connect(self._on_oauth_failed)
        self._oauth_worker.start()

    def _on_oauth_success(self, account: YouTubeAccount) -> None:
        self.add_btn.setEnabled(True)
        self.add_btn.setText("＋ 新增 / 登入 YouTube 帳號")
        self.refresh_table()
        self.accounts_changed.emit()
        QMessageBox.information(
            self,
            "授權成功",
            f"已成功登入 YouTube 頻道：{account.display_name}",
        )

    def _on_oauth_failed(self, error_msg: str) -> None:
        self.add_btn.setEnabled(True)
        self.add_btn.setText("＋ 新增 / 登入 YouTube 帳號")
        QMessageBox.critical(self, "授權失敗", error_msg)

    def _add_account(self) -> None:
        label, ok = QInputDialog.getText(
            self,
            "新增 YouTube 帳號",
            "請輸入方便辨識的備註標籤（選填，例如：主頻道、備份帳號）：",
        )
        if not ok:
            return
        self._start_oauth(custom_label=label.strip())

    def _reauth_selected(self) -> None:
        acc_id = self._selected_account_id()
        if not acc_id:
            QMessageBox.information(self, "提示", "請先從表格中選取一個帳號。")
            return
        self._start_oauth(existing_account_id=acc_id)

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
            "確定要移除此 YouTube 帳號與本機授權 Token 嗎？",
            QMessageBox.StandardButton.Yes | QMessageBox.StandardButton.No,
        )
        if reply == QMessageBox.StandardButton.Yes:
            self._account_manager.remove_account(acc_id)
            self.refresh_table()
            self.accounts_changed.emit()
