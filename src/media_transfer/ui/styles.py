"""Modern dark QSS theme for Linux, macOS, and Windows 11."""

DARK_STYLESHEET = """
QWidget {
    background-color: #0f172a;
    color: #e2e8f0;
    font-family: "Microsoft JhengHei UI", "PingFang TC", "Noto Sans CJK TC", "Segoe UI", sans-serif;
    font-size: 13px;
}

QMainWindow {
    background-color: #0f172a;
}

QTabWidget::pane {
    border: 1px solid #1e293b;
    border-radius: 8px;
    background-color: #111c33;
    top: -1px;
}

QTabBar::tab {
    background-color: #1e293b;
    color: #94a3b8;
    padding: 9px 18px;
    margin-right: 4px;
    border-top-left-radius: 8px;
    border-top-right-radius: 8px;
    font-weight: 600;
}

QTabBar::tab:selected {
    background-color: #2563eb;
    color: #ffffff;
}

QTabBar::tab:hover:!selected {
    background-color: #334155;
    color: #f8fafc;
}

QGroupBox {
    border: 1px solid #1e293b;
    border-radius: 8px;
    margin-top: 12px;
    padding: 12px;
    background-color: #131f38;
    font-weight: 600;
    color: #cbd5e1;
}

QGroupBox::title {
    subcontrol-origin: margin;
    left: 12px;
    padding: 0 6px;
    color: #93c5fd;
}

QLineEdit, QPlainTextEdit, QComboBox, QSpinBox {
    background-color: #0b1220;
    border: 1px solid #334155;
    border-radius: 6px;
    padding: 6px 10px;
    color: #f1f5f9;
    selection-background-color: #2563eb;
}

QLineEdit:focus, QPlainTextEdit:focus, QComboBox:focus, QSpinBox:focus {
    border: 1px solid #3b82f6;
}

QComboBox::drop-down {
    border: none;
    width: 24px;
}

QComboBox QAbstractItemView {
    background-color: #0f172a;
    border: 1px solid #334155;
    selection-background-color: #2563eb;
    color: #f1f5f9;
}

QPushButton {
    background-color: #1e293b;
    border: 1px solid #334155;
    border-radius: 6px;
    padding: 7px 14px;
    color: #f1f5f9;
    font-weight: 600;
}

QPushButton:hover {
    background-color: #334155;
    border-color: #475569;
}

QPushButton:pressed {
    background-color: #0f172a;
}

QPushButton:disabled {
    background-color: #1e293b;
    color: #64748b;
    border-color: #1e293b;
}

QPushButton#primaryButton {
    background-color: #2563eb;
    border: 1px solid #3b82f6;
    color: #ffffff;
    padding: 8px 18px;
}

QPushButton#primaryButton:hover {
    background-color: #1d4ed8;
}

QPushButton#dangerButton {
    background-color: #991b1b;
    border: 1px solid #dc2626;
    color: #ffffff;
}

QPushButton#dangerButton:hover {
    background-color: #b91c1c;
}

QTableWidget {
    background-color: #0b1220;
    border: 1px solid #1e293b;
    border-radius: 6px;
    gridline-color: #1e293b;
    selection-background-color: #1e3a8a;
}

QHeaderView::section {
    background-color: #1e293b;
    color: #cbd5e1;
    padding: 6px 8px;
    border: none;
    border-right: 1px solid #0f172a;
    font-weight: 600;
}

QProgressBar {
    background-color: #1e293b;
    border: 1px solid #334155;
    border-radius: 5px;
    text-align: center;
    color: #ffffff;
    font-weight: 600;
    min-height: 20px;
}

QProgressBar::chunk {
    background-color: #2563eb;
    border-radius: 4px;
}

QCheckBox {
    spacing: 8px;
    color: #e2e8f0;
    font-weight: 500;
}

QCheckBox::indicator {
    width: 18px;
    height: 18px;
    border-radius: 4px;
    border: 2px solid #475569;
    background-color: #0b1220;
}

QCheckBox::indicator:hover {
    border-color: #60a5fa;
}

QCheckBox::indicator:checked {
    background-color: #10b981;
    border-color: #34d399;
}

QCheckBox#autoUploadCheck {
    background-color: #0f2942;
    border: 1px solid #38bdf8;
    border-radius: 6px;
    padding: 5px 12px;
    color: #e0f2fe;
    font-weight: 700;
}

QCheckBox#autoUploadCheck:checked {
    background-color: #064e3b;
    border: 1px solid #34d399;
    color: #ecfdf5;
}

QSlider::groove:horizontal {
    height: 6px;
    background: #1e293b;
    border-radius: 3px;
}

QSlider::sub-page:horizontal {
    background: #2563eb;
    border-radius: 3px;
}

QSlider::handle:horizontal {
    background: #60a5fa;
    border: 2px solid #eff6ff;
    width: 16px;
    height: 16px;
    margin: -6px 0;
    border-radius: 9px;
}

QSlider::handle:horizontal:hover {
    background: #93c5fd;
}

QStatusBar {
    background-color: #0b1220;
    color: #94a3b8;
    border-top: 1px solid #1e293b;
}
"""
