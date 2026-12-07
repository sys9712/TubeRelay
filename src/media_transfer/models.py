"""Data models for download/convert/upload tasks and YouTube accounts."""

from __future__ import annotations

import uuid
from dataclasses import dataclass, field
from enum import Enum
from typing import Optional


class OutputFormat(str, Enum):
    MP4_BEST = "mp4_best"
    MP4_1080P = "mp4_1080p"
    MP4_720P = "mp4_720p"
    MKV_BEST = "mkv_best"
    MP3_320 = "mp3_320"
    M4A_256 = "m4a_256"

    @property
    def label(self) -> str:
        return {
            OutputFormat.MP4_BEST: "MP4 (最佳畫質)",
            OutputFormat.MP4_1080P: "MP4 (1080p)",
            OutputFormat.MP4_720P: "MP4 (720p)",
            OutputFormat.MKV_BEST: "MKV (原始高畫質封裝)",
            OutputFormat.MP3_320: "MP3 (純音訊 320kbps)",
            OutputFormat.M4A_256: "M4A (純音訊 AAC 256kbps)",
        }[self]

    @property
    def extension(self) -> str:
        return {
            OutputFormat.MP4_BEST: "mp4",
            OutputFormat.MP4_1080P: "mp4",
            OutputFormat.MP4_720P: "mp4",
            OutputFormat.MKV_BEST: "mkv",
            OutputFormat.MP3_320: "mp3",
            OutputFormat.M4A_256: "m4a",
        }[self]

    @property
    def is_audio_only(self) -> bool:
        return self in (OutputFormat.MP3_320, OutputFormat.M4A_256)


class TaskStatus(str, Enum):
    QUEUED = "queued"
    DOWNLOADING = "downloading"
    CONVERTING = "converting"
    UPLOADING = "uploading"
    COMPLETED = "completed"
    FAILED = "failed"
    CANCELLED = "cancelled"

    @property
    def label(self) -> str:
        return {
            TaskStatus.QUEUED: "等待中",
            TaskStatus.DOWNLOADING: "下載中",
            TaskStatus.CONVERTING: "轉檔中",
            TaskStatus.UPLOADING: "上傳 YouTube 中",
            TaskStatus.COMPLETED: "已完成",
            TaskStatus.FAILED: "失敗",
            TaskStatus.CANCELLED: "已取消",
        }[self]


class PrivacyStatus(str, Enum):
    PRIVATE = "private"
    UNLISTED = "unlisted"
    PUBLIC = "public"

    @property
    def label(self) -> str:
        return {
            PrivacyStatus.PRIVATE: "私人 (Private)",
            PrivacyStatus.UNLISTED: "不公開 (Unlisted)",
            PrivacyStatus.PUBLIC: "公開 (Public)",
        }[self]


class YouTubeAuthMode(str, Enum):
    API = "api"
    BROWSER = "browser"

    @property
    def label(self) -> str:
        return {
            YouTubeAuthMode.API: "官方 API",
            YouTubeAuthMode.BROWSER: "瀏覽器 (免 API)",
        }[self]


@dataclass
class YouTubeAccount:
    account_id: str
    channel_id: str
    channel_title: str
    custom_label: str = ""
    token_filename: str = ""
    is_default: bool = False
    auth_mode: str = "api"  # "api" | "browser"
    profile_dir: str = ""

    @property
    def mode_enum(self) -> YouTubeAuthMode:
        return YouTubeAuthMode.BROWSER if self.auth_mode == "browser" else YouTubeAuthMode.API

    @property
    def display_name(self) -> str:
        tag = "[瀏覽器]" if self.auth_mode == "browser" else "[API]"
        base = (
            f"{self.custom_label} ({self.channel_title})"
            if self.custom_label and self.custom_label != self.channel_title
            else (self.channel_title or self.account_id)
        )
        return f"{tag} {base}"

    def to_dict(self) -> dict:
        return {
            "account_id": self.account_id,
            "channel_id": self.channel_id,
            "channel_title": self.channel_title,
            "custom_label": self.custom_label,
            "token_filename": self.token_filename,
            "is_default": self.is_default,
            "auth_mode": self.auth_mode,
            "profile_dir": self.profile_dir,
        }

    @classmethod
    def from_dict(cls, data: dict) -> YouTubeAccount:
        auth_mode = data.get("auth_mode", "api")
        return cls(
            account_id=data["account_id"],
            channel_id=data.get("channel_id", ""),
            channel_title=data.get("channel_title", "YouTube 頻道"),
            custom_label=data.get("custom_label", ""),
            token_filename=data.get("token_filename", f"{data['account_id']}.json"),
            is_default=bool(data.get("is_default", False)),
            auth_mode=auth_mode,
            profile_dir=data.get("profile_dir", ""),
        )


@dataclass
class UploadOptions:
    enabled: bool = False
    account_id: str = ""
    title_override: str = ""
    description: str = ""
    tags: list[str] = field(default_factory=list)
    privacy_status: PrivacyStatus = PrivacyStatus.PRIVATE
    category_id: str = "22"  # People & Blogs
    made_for_kids: bool = False

    def __post_init__(self) -> None:
        if not isinstance(self.privacy_status, PrivacyStatus):
            self.privacy_status = PrivacyStatus(str(self.privacy_status))


@dataclass
class MediaTask:
    url: str
    output_dir: str
    output_format: OutputFormat = OutputFormat.MP4_BEST
    upload_options: UploadOptions = field(default_factory=UploadOptions)
    task_id: str = field(default_factory=lambda: uuid.uuid4().hex[:10])
    title: str = ""
    status: TaskStatus = TaskStatus.QUEUED
    progress: float = 0.0
    speed_text: str = ""
    eta_text: str = ""
    output_path: str = ""
    thumbnail_path: str = ""
    youtube_video_id: str = ""
    youtube_url: str = ""
    error_message: str = ""
    source_local_file: Optional[str] = None

    def __post_init__(self) -> None:
        if not isinstance(self.output_format, OutputFormat):
            self.output_format = OutputFormat(str(self.output_format))
        if not isinstance(self.status, TaskStatus):
            self.status = TaskStatus(str(self.status))
