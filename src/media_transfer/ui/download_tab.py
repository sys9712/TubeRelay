"""Batch download, format selection, auto-YouTube upload, and live task queue tab."""

from __future__ import annotations

import os
import platform
import subprocess
import re
from pathlib import Path
from typing import Callable

from PySide6.QtCore import Qt, QUrl
from PySide6.QtGui import QDesktopServices, QGuiApplication
from PySide6.QtWidgets import (
    QAbstractItemView,
    QCheckBox,
    QComboBox,
    QFileDialog,
    QGroupBox,
    QHBoxLayout,
    QHeaderView,
    QLabel,
    QLineEdit,
    QMessageBox,
    QPlainTextEdit,
    QProgressBar,
    QPushButton,
    QTableWidget,
    QTableWidgetItem,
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
    TaskStatus,
    UploadOptions,
)

_URL_PATTERN = re.compile(r"https?://[^\s,;\"'<>]+")


def extract_urls(raw_text: str) -> list[str]:
    """Extract multiple http(s) URLs from text (handles newlines, spaces, commas, or concatenated URLs)."""
    # Split concatenated URLs like "https://a.comhttps://b.com"
    normalized = re.sub(r"(?<!^)(https?://)", r" \1", raw_text)
    seen: set[str] = set()
    result: list[str] = []
    for line in normalized.splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        matches = _URL_PATTERN.findall(stripped)
        for url in matches:
            cleaned = url.rstrip(".,;)")
            if cleaned and cleaned not in seen:
                seen.add(cleaned)
                result.append(cleaned)
    return result


def open_path_in_file_manager(path_str: str) -> None:
    target = Path(path_str)
    folder = target.parent if target.is_file() else target
    if not folder.exists():
        return
    system = platform.system()
    if system == "Windows":
        os.startfile(str(folder))  # type: ignore[attr-defined]
    elif system == "Darwin":
        subprocess.Popen(["open", str(folder)])
    else:
        subprocess.Popen(["xdg-open", str(folder)])


class DownloadTab(QWidget):
    """Main tab for pasting batch URLs and monitoring download/convert/upload tasks."""

    def __init__(
        self,
        settings_provider: Callable[[], AppSettings],
        account_manager: YouTubeAccountManager,
        queue_manager: TaskQueueManager,
        parent: QWidget | None = None,
    ) -> None:
        super().__init__(parent)
        self._settings_provider = settings_provider
        self._account_manager = account_manager
        self._queue_manager = queue_manager
        self._row_by_task_id: dict[str, int] = {}

        self._build_ui()
        self.refresh_accounts()
        self.sync_default_output_dir()

    def _build_ui(self) -> None:
        layout = QVBoxLayout(self)
        layout.setSpacing(12)
        layout.setContentsMargins(14, 14, 14, 14)

        # --- Top input group ---
        input_group = QGroupBox("批次影音連結（可一次貼上多個網址：支援換行、空白、逗號分隔或匯入 .txt）")
        input_layout = QVBoxLayout(input_group)

        self.url_input = QPlainTextEdit()
        self.url_input.setPlaceholderText(
            "在此貼上一個或多個影音網址（可換行、空白或逗號分隔），例如：\n"
            "https://www.youtube.com/watch?v=...\n"
            "https://www.bilibili.com/video/BV...\n"
            "https://x.com/.../status/..."
        )
        self.url_input.setMinimumHeight(105)
        self.url_input.setMaximumHeight(160)
        self.url_input.setLineWrapMode(QPlainTextEdit.LineWrapMode.NoWrap)
        self.url_input.textChanged.connect(self._update_url_count)
        input_layout.addWidget(self.url_input)

        # Options row 1: Format + Output Dir + Quick paste/import/clear
        opt_row1 = QHBoxLayout()
        opt_row1.addWidget(QLabel("輸出格式："))
        self.format_combo = QComboBox()
        for fmt in OutputFormat:
            self.format_combo.addItem(fmt.label, fmt)
        opt_row1.addWidget(self.format_combo)

        opt_row1.addSpacing(10)
        opt_row1.addWidget(QLabel("儲存資料夾："))
        self.output_dir_edit = QLineEdit()
        self.output_dir_edit.setMinimumWidth(200)
        opt_row1.addWidget(self.output_dir_edit, stretch=1)

        browse_btn = QPushButton("選擇...")
        browse_btn.clicked.connect(self._browse_output_dir)
        opt_row1.addWidget(browse_btn)

        paste_btn = QPushButton("貼上附加")
        paste_btn.clicked.connect(self._paste_clipboard)
        opt_row1.addWidget(paste_btn)

        import_btn = QPushButton("匯入 .txt")
        import_btn.clicked.connect(self._import_urls_from_file)
        opt_row1.addWidget(import_btn)

        clear_input_btn = QPushButton("清空")
        clear_input_btn.clicked.connect(self.url_input.clear)
        opt_row1.addWidget(clear_input_btn)

        input_layout.addLayout(opt_row1)

        # Live URL count indicator
        self.url_count_label = QLabel("已偵測有效網址：0 個")
        self.url_count_label.setStyleSheet("color: #93c5fd; font-size: 12px;")
        input_layout.addWidget(self.url_count_label)

        # Options row 2: Auto-upload to specified YouTube account (prominent & default checked when account exists)
        opt_row2 = QHBoxLayout()
        self.auto_upload_check = QCheckBox("自動上傳至 YouTube（已開啟）")
        self.auto_upload_check.setObjectName("autoUploadCheck")
        self.auto_upload_check.toggled.connect(self._toggle_upload_controls)
        opt_row2.addWidget(self.auto_upload_check)

        opt_row2.addWidget(QLabel("目標帳號："))
        self.account_combo = QComboBox()
        self.account_combo.setMinimumWidth(200)
        self.account_combo.setEnabled(False)
        opt_row2.addWidget(self.account_combo)

        opt_row2.addWidget(QLabel("隱私權："))
        self.privacy_combo = QComboBox()
        for priv in PrivacyStatus:
            self.privacy_combo.addItem(priv.label, priv)
        self.privacy_combo.setEnabled(False)
        opt_row2.addWidget(self.privacy_combo)

        opt_row2.addStretch(1)

        self.start_btn = QPushButton("加入佇列並開始")
        self.start_btn.setObjectName("primaryButton")
        self.start_btn.clicked.connect(self._enqueue_urls)
        opt_row2.addWidget(self.start_btn)

        input_layout.addLayout(opt_row2)

        # Options row 3: YouTube Tags input right on main tab
        opt_row3 = QHBoxLayout()
        opt_row3.addWidget(QLabel("YouTube 標籤 (Tags)："))
        self.tags_edit = QLineEdit()
        self.tags_edit.setPlaceholderText("以逗號分隔多個標籤，例如：動物, 療癒, 備份（支援全形/半形逗號，留空沿用設定預設值）")
        self.tags_edit.setText(self._settings_provider().default_tags)
        opt_row3.addWidget(self.tags_edit, stretch=1)
        input_layout.addLayout(opt_row3)

        layout.addWidget(input_group)

        # --- Queue table ---
        queue_group = QGroupBox("任務佇列與即時進度")
        queue_layout = QVBoxLayout(queue_group)

        self.table = QTableWidget(0, 6)
        self.table.setHorizontalHeaderLabels(
            ["標題 / 來源", "格式", "狀態", "即時進度", "速度 / 剩餘時間", "操作"]
        )
        self.table.setSelectionBehavior(QAbstractItemView.SelectionBehavior.SelectRows)
        self.table.setEditTriggers(QAbstractItemView.EditTrigger.NoEditTriggers)
        self.table.verticalHeader().setVisible(False)
        self.table.setAlternatingRowColors(False)

        header = self.table.horizontalHeader()
        header.setSectionResizeMode(0, QHeaderView.ResizeMode.Stretch)
        header.setSectionResizeMode(1, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(2, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(3, QHeaderView.ResizeMode.Fixed)
        self.table.setColumnWidth(3, 180)
        header.setSectionResizeMode(4, QHeaderView.ResizeMode.ResizeToContents)
        header.setSectionResizeMode(5, QHeaderView.ResizeMode.Fixed)
        self.table.setColumnWidth(5, 230)

        queue_layout.addWidget(self.table)

        # Bottom queue actions
        bottom_row = QHBoxLayout()
        clear_done_btn = QPushButton("清除已完成 / 失敗項目")
        clear_done_btn.clicked.connect(self._clear_finished)
        bottom_row.addWidget(clear_done_btn)

        open_dir_btn = QPushButton("開啟輸出資料夾")
        open_dir_btn.clicked.connect(lambda: open_path_in_file_manager(self.output_dir_edit.text()))
        bottom_row.addWidget(open_dir_btn)

        bottom_row.addStretch(1)
        self.summary_label = QLabel("目前佇列：0 項")
        bottom_row.addWidget(self.summary_label)

        queue_layout.addLayout(bottom_row)
        layout.addWidget(queue_group, stretch=1)

        # --- Live activity log ---
        log_group = QGroupBox("即時執行日誌（可檢視 yt-dlp / FFmpeg / YouTube 上傳詳細狀態與錯誤訊息）")
        log_layout = QVBoxLayout(log_group)
        self.log_view = QPlainTextEdit()
        self.log_view.setReadOnly(True)
        self.log_view.setMaximumBlockCount(400)
        self.log_view.setMaximumHeight(115)
        self.log_view.setPlaceholderText("任務開始後，這裡會顯示即時解析、下載、轉檔與錯誤訊息...")
        log_layout.addWidget(self.log_view)
        layout.addWidget(log_group)

        self._last_status_by_task_id: dict[str, TaskStatus] = {}
        self._user_toggled_auto_upload = False
        self._toggle_upload_controls(self.auto_upload_check.isChecked())

    def append_log(self, message: str) -> None:
        self.log_view.appendPlainText(message)

    def sync_default_output_dir(self) -> None:
        settings = self._settings_provider()
        if not self.output_dir_edit.text().strip():
            self.output_dir_edit.setText(settings.output_dir)
        if not self.tags_edit.text().strip() and settings.default_tags:
            self.tags_edit.setText(settings.default_tags)

    def refresh_accounts(self) -> None:
        current_id = self.account_combo.currentData()
        self.account_combo.clear()
        accounts = self._account_manager.list_accounts()
        if not accounts:
            self.account_combo.addItem("（尚未登入任何 YouTube 帳號）", "")
            self.auto_upload_check.setChecked(False)
            return
        selected_idx = 0
        for idx, acc in enumerate(accounts):
            label = f"★ {acc.display_name}" if acc.is_default else acc.display_name
            self.account_combo.addItem(label, acc.account_id)
            if current_id and acc.account_id == current_id:
                selected_idx = idx
            elif not current_id and acc.is_default:
                selected_idx = idx
        self.account_combo.setCurrentIndex(selected_idx)
        if not self._user_toggled_auto_upload and self._settings_provider().auto_upload_default:
            self.auto_upload_check.setChecked(True)

    def _toggle_upload_controls(self, checked: bool) -> None:
        if self.sender() is self.auto_upload_check:
            self._user_toggled_auto_upload = True
        self.auto_upload_check.setText(
            "✓ 自動上傳至 YouTube：已開啟" if checked else "自動上傳至 YouTube：未開啟（點此啟用）"
        )
        self.account_combo.setEnabled(checked)
        self.privacy_combo.setEnabled(checked)
        self.tags_edit.setEnabled(checked)

    def _browse_output_dir(self) -> None:
        chosen = QFileDialog.getExistingDirectory(self, "選擇輸出資料夾", self.output_dir_edit.text())
        if chosen:
            self.output_dir_edit.setText(chosen)

    def _update_url_count(self) -> None:
        urls = extract_urls(self.url_input.toPlainText())
        self.url_count_label.setText(f"已偵測有效網址：{len(urls)} 個")

    def _paste_clipboard(self) -> None:
        clipboard = QGuiApplication.clipboard()
        text = clipboard.text().strip()
        if text:
            existing = self.url_input.toPlainText().strip()
            combined = f"{existing}\n{text}" if existing else text
            self.url_input.setPlainText(combined)

    def _import_urls_from_file(self) -> None:
        path, _ = QFileDialog.getOpenFileName(
            self, "選擇網址清單文字檔", "", "文字檔 (*.txt);;所有檔案 (*)"
        )
        if not path:
            return
        try:
            content = Path(path).read_text(encoding="utf-8", errors="ignore").strip()
            if content:
                existing = self.url_input.toPlainText().strip()
                combined = f"{existing}\n{content}" if existing else content
                self.url_input.setPlainText(combined)
        except Exception as exc:
            QMessageBox.warning(self, "讀取失敗", f"無法讀取檔案：{exc}")

    def _parse_tags(self) -> list[str]:
        raw = self.tags_edit.text().strip() or self._settings_provider().default_tags
        return [t.strip() for t in re.split(r"[,，]", raw) if t.strip()]

    def _enqueue_urls(self) -> None:
        urls = extract_urls(self.url_input.toPlainText())
        if not urls:
            QMessageBox.information(self, "提示", "請先貼上至少一個有效的 http:// 或 https:// 影音連結。")
            return

        output_dir = self.output_dir_edit.text().strip() or self._settings_provider().output_dir
        output_format = OutputFormat(self.format_combo.currentData())
        auto_upload = self.auto_upload_check.isChecked()
        account_id = self.account_combo.currentData() or ""

        if auto_upload and not account_id:
            QMessageBox.warning(
                self,
                "尚未設定 YouTube 帳號",
                "您勾選了「自動上傳至 YouTube」，但尚未登入任何帳號。\n"
                "請先前往「YouTube 帳號管理」分頁新增帳號。",
            )
            return

        settings = self._settings_provider()
        tags = self._parse_tags()

        for url in urls:
            upload_opts = UploadOptions(
                enabled=auto_upload,
                account_id=account_id,
                description=settings.default_description,
                tags=tags,
                privacy_status=PrivacyStatus(self.privacy_combo.currentData()),
                category_id=settings.default_category_id,
                made_for_kids=settings.default_made_for_kids,
            )
            task = MediaTask(
                url=url,
                output_dir=output_dir,
                output_format=output_format,
                upload_options=upload_opts,
            )
            self._queue_manager.enqueue(task)

        self.url_input.clear()

    def _retry_task(self, old_task: MediaTask) -> None:
        new_task = MediaTask(
            url=old_task.url,
            output_dir=old_task.output_dir,
            output_format=old_task.output_format,
            upload_options=old_task.upload_options,
            title=old_task.title,
            source_local_file=old_task.source_local_file,
        )
        self._queue_manager.enqueue(new_task)

    def _upload_completed_task(self, old_task: MediaTask) -> None:
        account_id = self.account_combo.currentData() or ""
        if not account_id:
            default_acc = self._account_manager.get_default_account()
            account_id = default_acc.account_id if default_acc else ""
        if not account_id:
            QMessageBox.warning(
                self,
                "尚未設定 YouTube 帳號",
                "請先前往「YouTube 帳號管理」分頁登入至少一個 YouTube 帳號。",
            )
            return

        settings = self._settings_provider()
        tags = self._parse_tags()
        upload_opts = UploadOptions(
            enabled=True,
            account_id=account_id,
            title_override=old_task.title,
            description=settings.default_description,
            tags=tags,
            privacy_status=PrivacyStatus(self.privacy_combo.currentData()),
            category_id=settings.default_category_id,
            made_for_kids=settings.default_made_for_kids,
        )
        upload_task = MediaTask(
            url=f"local://{Path(old_task.output_path).name}",
            output_dir=old_task.output_dir,
            output_format=old_task.output_format,
            upload_options=upload_opts,
            title=old_task.title,
            source_local_file=old_task.output_path,
        )
        self._queue_manager.enqueue(upload_task)

    def update_task_row(self, task: MediaTask) -> None:
        """Thread-safe slot called on the UI thread when a task updates."""
        is_new_row = task.task_id not in self._row_by_task_id
        if is_new_row:
            row = self.table.rowCount()
            self.table.insertRow(row)
            self._row_by_task_id[task.task_id] = row

            self.table.setItem(row, 0, QTableWidgetItem(""))
            self.table.setItem(row, 1, QTableWidgetItem(""))
            self.table.setItem(row, 2, QTableWidgetItem(""))

            pbar = QProgressBar()
            pbar.setRange(0, 100)
            pbar.setValue(0)
            self.table.setCellWidget(row, 3, pbar)

            self.table.setItem(row, 4, QTableWidgetItem(""))
            self.table.setRowHeight(row, 40)

        row = self._row_by_task_id[task.task_id]
        title_text = task.title or task.url
        has_second_line = False
        if task.error_message and task.status == TaskStatus.FAILED:
            title_text = f"{title_text}\n錯誤：{task.error_message}"
            has_second_line = True
        elif task.youtube_url:
            title_text = f"{title_text}\nYouTube：{task.youtube_url}"
            has_second_line = True

        self.table.setRowHeight(row, 54 if has_second_line else 40)

        title_item = self.table.item(row, 0)
        if title_item:
            title_item.setText(title_text)
            title_item.setToolTip(title_text)

        fmt_item = self.table.item(row, 1)
        if fmt_item:
            fmt_item.setText(task.output_format.extension.upper())
            fmt_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)

        status_item = self.table.item(row, 2)
        if status_item:
            status_item.setText(task.status.label)
            status_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)

        pbar = self.table.cellWidget(row, 3)
        if isinstance(pbar, QProgressBar):
            pbar.setValue(int(max(0, min(100, task.progress))))

        speed_eta = " / ".join(x for x in (task.speed_text, task.eta_text) if x)
        speed_item = self.table.item(row, 4)
        if speed_item:
            speed_item.setText(speed_eta or "—")
            speed_item.setTextAlignment(Qt.AlignmentFlag.AlignCenter)

        prev_status = self._last_status_by_task_id.get(task.task_id)
        if is_new_row or prev_status != task.status:
            self._last_status_by_task_id[task.task_id] = task.status
            self.table.setCellWidget(row, 5, self._create_action_widget(task))

        self._update_summary()

    def _create_action_widget(self, task: MediaTask) -> QWidget:
        widget = QWidget()
        h = QHBoxLayout(widget)
        h.setContentsMargins(4, 2, 4, 2)
        h.setSpacing(6)

        if task.status in (
            TaskStatus.QUEUED,
            TaskStatus.DOWNLOADING,
            TaskStatus.CONVERTING,
            TaskStatus.UPLOADING,
        ):
            cancel_btn = QPushButton("取消")
            cancel_btn.setObjectName("dangerButton")
            cancel_btn.clicked.connect(lambda: self._queue_manager.cancel_task(task.task_id))
            h.addWidget(cancel_btn)
        else:
            if task.status in (TaskStatus.FAILED, TaskStatus.CANCELLED):
                retry_btn = QPushButton("重試")
                retry_btn.clicked.connect(lambda: self._retry_task(task))
                h.addWidget(retry_btn)
            if task.output_path and Path(task.output_path).exists():
                open_btn = QPushButton("資料夾")
                open_btn.clicked.connect(lambda: open_path_in_file_manager(task.output_path))
                h.addWidget(open_btn)
                if not task.youtube_url:
                    up_btn = QPushButton("上傳 YouTube")
                    up_btn.setObjectName("primaryButton")
                    up_btn.clicked.connect(lambda: self._upload_completed_task(task))
                    h.addWidget(up_btn)
            if task.youtube_url:
                yt_btn = QPushButton("開 YouTube")
                yt_btn.clicked.connect(lambda: QDesktopServices.openUrl(QUrl(task.youtube_url)))
                h.addWidget(yt_btn)

        h.addStretch(1)
        return widget

    def _clear_finished(self) -> None:
        removed_ids = set(self._queue_manager.remove_finished_tasks())
        if not removed_ids:
            return
        self.table.setRowCount(0)
        self._row_by_task_id.clear()
        self._last_status_by_task_id.clear()
        for task in self._queue_manager.list_tasks():
            self.update_task_row(task)
        self._update_summary()

    def _update_summary(self) -> None:
        tasks = self._queue_manager.list_tasks()
        active = sum(
            1
            for t in tasks
            if t.status in (TaskStatus.QUEUED, TaskStatus.DOWNLOADING, TaskStatus.CONVERTING, TaskStatus.UPLOADING)
        )
        done = sum(1 for t in tasks if t.status == TaskStatus.COMPLETED)
        self.summary_label.setText(f"目前佇列：{len(tasks)} 項（進行中 {active} / 已完成 {done}）")
