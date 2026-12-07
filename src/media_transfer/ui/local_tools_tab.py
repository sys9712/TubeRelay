"""Standalone local file converter and direct YouTube uploader tab."""

from __future__ import annotations

from pathlib import Path
from typing import Callable

from PySide6.QtWidgets import (
    QCheckBox,
    QComboBox,
    QFileDialog,
    QFormLayout,
    QGroupBox,
    QHBoxLayout,
    QLabel,
    QLineEdit,
    QMessageBox,
    QPlainTextEdit,
    QPushButton,
    QVBoxLayout,
    QWidget,
)

from media_transfer.config import AppSettings
from media_transfer.core.queue_manager import TaskQueueManager
from media_transfer.core.youtube_auth import YouTubeAccountManager
from media_transfer.models import (
    MediaTask,
    OutputFormat,
    PrivacyStatus,
    UploadOptions,
)


class LocalToolsTab(QWidget):
    """Convert local media files (MP4/MKV/MP3/M4A) or upload directly to a YouTube account."""

    def __init__(
        self,
        settings_provider: Callable[[], AppSettings],
        account_manager: YouTubeAccountManager,
        queue_manager: TaskQueueManager,
        on_task_submitted: Callable[[], None] | None = None,
        parent: QWidget | None = None,
    ) -> None:
        super().__init__(parent)
        self._settings_provider = settings_provider
        self._account_manager = account_manager
        self._queue_manager = queue_manager
        self._on_task_submitted = on_task_submitted

        self._build_ui()
        self.refresh_accounts()

    def _build_ui(self) -> None:
        layout = QVBoxLayout(self)
        layout.setSpacing(14)
        layout.setContentsMargins(14, 14, 14, 14)

        # --- File selection & conversion ---
        file_group = QGroupBox("本機檔案選擇與格式轉換 (FFmpeg)")
        file_form = QFormLayout(file_group)

        file_row = QHBoxLayout()
        self.file_edit = QLineEdit()
        self.file_edit.setPlaceholderText("選擇要轉檔或直接上傳 YouTube 的本機影音檔...")
        file_row.addWidget(self.file_edit, stretch=1)
        pick_btn = QPushButton("選擇檔案...")
        pick_btn.clicked.connect(self._pick_file)
        file_row.addWidget(pick_btn)
        file_form.addRow("來源檔案：", file_row)

        self.format_combo = QComboBox()
        for fmt in OutputFormat:
            self.format_combo.addItem(fmt.label, fmt)
        file_form.addRow("目標格式：", self.format_combo)

        out_row = QHBoxLayout()
        self.out_dir_edit = QLineEdit(self._settings_provider().output_dir)
        out_row.addWidget(self.out_dir_edit, stretch=1)
        out_btn = QPushButton("選擇資料夾...")
        out_btn.clicked.connect(self._pick_output_dir)
        out_row.addWidget(out_btn)
        file_form.addRow("轉檔輸出資料夾：", out_row)

        layout.addWidget(file_group)

        # --- YouTube Upload metadata ---
        yt_group = QGroupBox("上傳至指定 YouTube 帳號")
        yt_form = QFormLayout(yt_group)

        self.enable_upload_check = QCheckBox("處理後上傳至指定的 YouTube 帳號（若為純音訊將自動封裝成 MP4 上傳）")
        self.enable_upload_check.setChecked(True)
        yt_form.addRow(self.enable_upload_check)

        self.account_combo = QComboBox()
        yt_form.addRow("指定 YouTube 帳號：", self.account_combo)

        self.title_edit = QLineEdit()
        self.title_edit.setPlaceholderText("留空則自動使用檔名作為影片標題")
        yt_form.addRow("影片標題：", self.title_edit)

        self.desc_edit = QPlainTextEdit()
        self.desc_edit.setMaximumHeight(85)
        self.desc_edit.setPlaceholderText("輸入影片說明（選填）...")
        yt_form.addRow("影片說明：", self.desc_edit)

        self.tags_edit = QLineEdit()
        self.tags_edit.setPlaceholderText("以逗號分隔標籤，例如：音樂, 備份, 教學")
        yt_form.addRow("標籤 (Tags)：", self.tags_edit)

        priv_row = QHBoxLayout()
        self.privacy_combo = QComboBox()
        for priv in PrivacyStatus:
            self.privacy_combo.addItem(priv.label, priv)
        priv_row.addWidget(self.privacy_combo)

        self.kids_check = QCheckBox("內容為兒童打造 (Made for Kids)")
        priv_row.addWidget(self.kids_check)
        priv_row.addStretch(1)
        yt_form.addRow("隱私權與分級：", priv_row)

        layout.addWidget(yt_group)

        # --- Action buttons ---
        btn_row = QHBoxLayout()
        btn_row.addStretch(1)
        run_btn = QPushButton("加入任務佇列執行")
        run_btn.setObjectName("primaryButton")
        run_btn.clicked.connect(self._submit_task)
        btn_row.addWidget(run_btn)
        layout.addLayout(btn_row)
        layout.addStretch(1)

    def refresh_accounts(self) -> None:
        current_id = self.account_combo.currentData()
        self.account_combo.clear()
        accounts = self._account_manager.list_accounts()
        if not accounts:
            self.account_combo.addItem("（尚未登入任何 YouTube 帳號）", "")
            return
        selected = 0
        for idx, acc in enumerate(accounts):
            label = f"★ {acc.display_name}" if acc.is_default else acc.display_name
            self.account_combo.addItem(label, acc.account_id)
            if current_id and acc.account_id == current_id:
                selected = idx
            elif not current_id and acc.is_default:
                selected = idx
        self.account_combo.setCurrentIndex(selected)

    def _pick_file(self) -> None:
        path, _ = QFileDialog.getOpenFileName(
            self,
            "選擇本機影音檔案",
            self.out_dir_edit.text(),
            "影音檔案 (*.mp4 *.mkv *.mov *.avi *.webm *.mp3 *.m4a *.wav *.flac);;所有檔案 (*)",
        )
        if path:
            self.file_edit.setText(path)
            if not self.title_edit.text().strip():
                self.title_edit.setText(Path(path).stem)

    def _pick_output_dir(self) -> None:
        chosen = QFileDialog.getExistingDirectory(self, "選擇輸出資料夾", self.out_dir_edit.text())
        if chosen:
            self.out_dir_edit.setText(chosen)

    def _submit_task(self) -> None:
        src_path = self.file_edit.text().strip()
        if not src_path or not Path(src_path).is_file():
            QMessageBox.warning(self, "找不到檔案", "請先選擇有效的本機影音檔案。")
            return

        enable_upload = self.enable_upload_check.isChecked()
        account_id = self.account_combo.currentData() or ""
        if enable_upload and not account_id:
            QMessageBox.warning(
                self,
                "尚未設定 YouTube 帳號",
                "請先在「YouTube 帳號管理」新增並授權至少一個 YouTube 帳號。",
            )
            return

        tags = [t.strip() for t in self.tags_edit.text().split(",") if t.strip()]
        settings = self._settings_provider()

        upload_opts = UploadOptions(
            enabled=enable_upload,
            account_id=account_id,
            title_override=self.title_edit.text().strip(),
            description=self.desc_edit.toPlainText().strip(),
            tags=tags,
            privacy_status=PrivacyStatus(self.privacy_combo.currentData()),
            category_id=settings.default_category_id,
            made_for_kids=self.kids_check.isChecked(),
        )

        task = MediaTask(
            url=f"local://{Path(src_path).name}",
            output_dir=self.out_dir_edit.text().strip() or settings.output_dir,
            output_format=OutputFormat(self.format_combo.currentData()),
            upload_options=upload_opts,
            title=self.title_edit.text().strip() or Path(src_path).stem,
            source_local_file=src_path,
        )
        self._queue_manager.enqueue(task)
        if self._on_task_submitted:
            self._on_task_submitted()
