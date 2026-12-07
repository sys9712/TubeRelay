"""Application settings tab (output folder, ffmpeg, cookies, YouTube defaults)."""

from __future__ import annotations

from typing import Callable

from PySide6.QtCore import Qt, Signal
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
    QSlider,
    QVBoxLayout,
    QWidget,
)

from media_transfer.config import AppSettings
from media_transfer.core.binary_resolver import find_ffmpeg
from media_transfer.models import PrivacyStatus

BROWSER_CHOICES = [
    ("不使用瀏覽器 Cookies", ""),
    ("Chrome", "chrome"),
    ("Edge", "edge"),
    ("Firefox", "firefox"),
    ("Safari (macOS)", "safari"),
    ("Brave", "brave"),
]

YOUTUBE_CATEGORIES = [
    ("人物與網誌 (22)", "22"),
    ("娛樂 (24)", "24"),
    ("音樂 (10)", "10"),
    ("遊戲 (20)", "20"),
    ("教育 (27)", "27"),
    ("科學與技術 (28)", "28"),
    ("電影與動畫 (1)", "1"),
    ("教學與風格 (26)", "26"),
]


class SettingsTab(QWidget):
    """Settings UI for download engine, FFmpeg path, browser cookies, and YouTube defaults."""

    settings_saved = Signal(object)

    def __init__(
        self,
        settings_provider: Callable[[], AppSettings],
        save_settings_cb: Callable[[AppSettings], None],
        parent: QWidget | None = None,
    ) -> None:
        super().__init__(parent)
        self._settings_provider = settings_provider
        self._save_settings_cb = save_settings_cb

        self._build_ui()
        self._load_values()

    def _build_ui(self) -> None:
        layout = QVBoxLayout(self)
        layout.setSpacing(14)
        layout.setContentsMargins(14, 14, 14, 14)

        # --- General & Download ---
        gen_group = QGroupBox("一般與下載引擎設定")
        gen_form = QFormLayout(gen_group)

        out_row = QHBoxLayout()
        self.output_dir_edit = QLineEdit()
        out_row.addWidget(self.output_dir_edit, stretch=1)
        out_btn = QPushButton("選擇資料夾...")
        out_btn.clicked.connect(self._pick_output_dir)
        out_row.addWidget(out_btn)
        gen_form.addRow("預設輸出資料夾：", out_row)

        conc_row = QHBoxLayout()
        self.concurrency_slider = QSlider(Qt.Orientation.Horizontal)
        self.concurrency_slider.setRange(1, 6)
        self.concurrency_slider.setSingleStep(1)
        self.concurrency_slider.setPageStep(1)
        self.concurrency_slider.setTickPosition(QSlider.TickPosition.TicksBelow)
        self.concurrency_slider.setTickInterval(1)
        self.concurrency_value_label = QLabel("2 個任務")
        self.concurrency_value_label.setMinimumWidth(72)
        self.concurrency_value_label.setStyleSheet("color: #60a5fa; font-weight: 700;")
        self.concurrency_slider.valueChanged.connect(
            lambda v: self.concurrency_value_label.setText(f"{v} 個任務")
        )
        conc_row.addWidget(self.concurrency_slider, stretch=1)
        conc_row.addWidget(self.concurrency_value_label)
        gen_form.addRow("同時執行任務數（重啟生效）：", conc_row)

        ff_row = QHBoxLayout()
        self.ffmpeg_edit = QLineEdit()
        self.ffmpeg_edit.setPlaceholderText("留空自動偵測系統 PATH 或內建 ffmpeg")
        ff_row.addWidget(self.ffmpeg_edit, stretch=1)
        ff_btn = QPushButton("指定 ffmpeg...")
        ff_btn.clicked.connect(self._pick_ffmpeg)
        ff_row.addWidget(ff_btn)
        gen_form.addRow("FFmpeg 路徑：", ff_row)

        self.ffmpeg_status_label = QLabel("")
        gen_form.addRow("FFmpeg 偵測狀態：", self.ffmpeg_status_label)

        self.cookies_browser_combo = QComboBox()
        for label, val in BROWSER_CHOICES:
            self.cookies_browser_combo.addItem(label, val)
        gen_form.addRow("瀏覽器 Cookies（下載會員/限齡/B站高畫質）：", self.cookies_browser_combo)

        ck_row = QHBoxLayout()
        self.cookies_file_edit = QLineEdit()
        self.cookies_file_edit.setPlaceholderText("選填：Netscape 格式 cookies.txt（優先於瀏覽器選項）")
        ck_row.addWidget(self.cookies_file_edit, stretch=1)
        ck_btn = QPushButton("選擇 cookies.txt...")
        ck_btn.clicked.connect(self._pick_cookies_file)
        ck_row.addWidget(ck_btn)
        gen_form.addRow("Cookies 檔案：", ck_row)

        layout.addWidget(gen_group)

        # --- YouTube Defaults ---
        yt_group = QGroupBox("YouTube 上傳預設值")
        yt_form = QFormLayout(yt_group)

        self.privacy_combo = QComboBox()
        for priv in PrivacyStatus:
            self.privacy_combo.addItem(priv.label, priv.value)
        yt_form.addRow("預設隱私權：", self.privacy_combo)

        self.category_combo = QComboBox()
        for label, cat_id in YOUTUBE_CATEGORIES:
            self.category_combo.addItem(label, cat_id)
        yt_form.addRow("預設影片分類：", self.category_combo)

        self.tags_edit = QLineEdit()
        self.tags_edit.setPlaceholderText("以逗號分隔，例如：備份, 影音轉存")
        yt_form.addRow("預設標籤 (Tags)：", self.tags_edit)

        self.desc_edit = QPlainTextEdit()
        self.desc_edit.setMaximumHeight(70)
        yt_form.addRow("預設影片說明：", self.desc_edit)

        self.kids_check = QCheckBox("預設標記為「為兒童打造」")
        yt_form.addRow(self.kids_check)

        self.keep_local_check = QCheckBox("上傳 YouTube 成功後保留本機下載檔案")
        yt_form.addRow(self.keep_local_check)

        br_row = QHBoxLayout()
        self.browser_exe_edit = QLineEdit()
        self.browser_exe_edit.setPlaceholderText("留空自動偵測系統 Chrome / Edge / Chromium")
        br_row.addWidget(self.browser_exe_edit, stretch=1)
        br_btn = QPushButton("指定瀏覽器...")
        br_btn.clicked.connect(self._pick_browser_exe)
        br_row.addWidget(br_btn)
        yt_form.addRow("瀏覽器上傳引擎路徑：", br_row)

        self.browser_headless_check = QCheckBox("瀏覽器模式上傳時隱藏視窗（無頭模式，若遇 Google 驗證請取消勾選）")
        yt_form.addRow(self.browser_headless_check)

        layout.addWidget(yt_group)

        # --- Save ---
        btn_row = QHBoxLayout()
        btn_row.addStretch(1)
        save_btn = QPushButton("儲存設定")
        save_btn.setObjectName("primaryButton")
        save_btn.clicked.connect(self._save)
        btn_row.addWidget(save_btn)
        layout.addLayout(btn_row)
        layout.addStretch(1)

    def _load_values(self) -> None:
        s = self._settings_provider()
        self.output_dir_edit.setText(s.output_dir)
        self.concurrency_slider.setValue(s.max_concurrent_tasks)
        self.concurrency_value_label.setText(f"{s.max_concurrent_tasks} 個任務")
        self.ffmpeg_edit.setText(s.ffmpeg_path)
        self.cookies_file_edit.setText(s.cookies_file)
        self.tags_edit.setText(s.default_tags)
        self.desc_edit.setPlainText(s.default_description)
        self.kids_check.setChecked(s.default_made_for_kids)
        self.keep_local_check.setChecked(s.keep_local_after_upload)
        self.browser_exe_edit.setText(s.browser_executable_path)
        self.browser_headless_check.setChecked(s.browser_headless)

        self._select_combo_data(self.cookies_browser_combo, s.cookies_browser)
        self._select_combo_data(self.privacy_combo, s.default_privacy)
        self._select_combo_data(self.category_combo, s.default_category_id)
        self._refresh_ffmpeg_status()

    @staticmethod
    def _select_combo_data(combo: QComboBox, value: str) -> None:
        idx = combo.findData(value)
        if idx >= 0:
            combo.setCurrentIndex(idx)

    def _refresh_ffmpeg_status(self) -> None:
        found = find_ffmpeg(self.ffmpeg_edit.text().strip())
        if found:
            self.ffmpeg_status_label.setText(f"✓ 已偵測：{found}")
            self.ffmpeg_status_label.setStyleSheet("color: #4ade80;")
        else:
            self.ffmpeg_status_label.setText("✗ 未偵測到 ffmpeg（合併高畫質與轉檔需要 ffmpeg）")
            self.ffmpeg_status_label.setStyleSheet("color: #f87171;")

    def _pick_output_dir(self) -> None:
        chosen = QFileDialog.getExistingDirectory(self, "選擇預設輸出資料夾", self.output_dir_edit.text())
        if chosen:
            self.output_dir_edit.setText(chosen)

    def _pick_ffmpeg(self) -> None:
        path, _ = QFileDialog.getOpenFileName(self, "選擇 ffmpeg 執行檔")
        if path:
            self.ffmpeg_edit.setText(path)
            self._refresh_ffmpeg_status()

    def _pick_cookies_file(self) -> None:
        path, _ = QFileDialog.getOpenFileName(
            self, "選擇 cookies.txt", "", "Text Files (*.txt);;All Files (*)"
        )
        if path:
            self.cookies_file_edit.setText(path)

    def _pick_browser_exe(self) -> None:
        path, _ = QFileDialog.getOpenFileName(self, "選擇 Chrome / Edge / Chromium 執行檔")
        if path:
            self.browser_exe_edit.setText(path)

    def _save(self) -> None:
        s = self._settings_provider()
        s.output_dir = self.output_dir_edit.text().strip() or s.output_dir
        s.max_concurrent_tasks = self.concurrency_slider.value()
        s.ffmpeg_path = self.ffmpeg_edit.text().strip()
        s.cookies_browser = self.cookies_browser_combo.currentData() or ""
        s.cookies_file = self.cookies_file_edit.text().strip()
        s.default_privacy = self.privacy_combo.currentData() or "private"
        s.default_category_id = self.category_combo.currentData() or "22"
        s.default_tags = self.tags_edit.text().strip()
        s.default_description = self.desc_edit.toPlainText().strip()
        s.default_made_for_kids = self.kids_check.isChecked()
        s.keep_local_after_upload = self.keep_local_check.isChecked()
        s.browser_executable_path = self.browser_exe_edit.text().strip()
        s.browser_headless = self.browser_headless_check.isChecked()

        self._save_settings_cb(s)
        self._refresh_ffmpeg_status()
        self.settings_saved.emit(s)
        QMessageBox.information(self, "已儲存", "設定已儲存。")
