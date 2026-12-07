"""Unified YouTube uploader supporting both Official API v3 and Browser Studio modes."""

from __future__ import annotations

import random
import threading
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Callable, Optional

from googleapiclient.discovery import build
from googleapiclient.errors import HttpError
from googleapiclient.http import MediaFileUpload

from media_transfer.core.youtube_auth import YouTubeAccountManager
from media_transfer.core.youtube_browser_uploader import (
    BrowserUploadCancelled,
    BrowserUploadError,
    upload_video_via_browser,
)
from media_transfer.models import UploadOptions

RETRIABLE_STATUS_CODES = {500, 502, 503, 504}
MAX_RETRIES = 5
CHUNK_SIZE_BYTES = 4 * 1024 * 1024  # 4 MB chunks


class YouTubeUploadError(RuntimeError):
    """Raised when uploading a video to YouTube fails."""


class YouTubeUploadCancelled(RuntimeError):
    """Raised when a YouTube upload is cancelled by the user."""


@dataclass
class YouTubeUploadResult:
    video_id: str
    url: str
    title: str


def upload_video_to_youtube(
    account_manager: YouTubeAccountManager,
    video_path: str,
    options: UploadOptions,
    fallback_title: str = "",
    fallback_description: str = "",
    browser_executable_path: str = "",
    browser_headless: bool = False,
    progress_callback: Optional[Callable[[float, str], None]] = None,
    log_callback: Optional[Callable[[str], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> YouTubeUploadResult:
    """Upload a local video file to the specified YouTube account (API or Browser mode)."""
    src = Path(video_path)
    if not src.is_file():
        raise YouTubeUploadError(f"找不到要上傳的影片檔案：{video_path}")

    account_id = options.account_id
    account = (
        account_manager.get_account(account_id)
        if account_id
        else account_manager.get_default_account()
    )
    if account is None:
        raise YouTubeUploadError("尚未設定任何 YouTube 帳號，請先於「YouTube 帳號管理」登入帳號。")

    # Dispatch to Browser Studio uploader if this account was logged in via browser mode
    if account.auth_mode == "browser":
        try:
            video_id, video_url, title = upload_video_via_browser(
                profile_dir=str(account_manager.profile_path_for(account)),
                channel_id=account.channel_id,
                video_path=str(src),
                options=options,
                fallback_title=fallback_title,
                fallback_description=fallback_description,
                configured_browser=browser_executable_path,
                headless=browser_headless,
                progress_callback=progress_callback,
                log_callback=log_callback,
                cancel_event=cancel_event,
            )
            return YouTubeUploadResult(video_id=video_id, url=video_url, title=title)
        except BrowserUploadCancelled as exc:
            raise YouTubeUploadCancelled(str(exc)) from exc
        except BrowserUploadError as exc:
            raise YouTubeUploadError(str(exc)) from exc

    # Official YouTube Data API v3 resumable upload
    creds = account_manager.get_credentials(account.account_id)
    youtube = build("youtube", "v3", credentials=creds, cache_discovery=False)

    title = (options.title_override or fallback_title or src.stem).strip()[:100]
    description = (options.description or fallback_description or "").strip()[:5000]
    tags = [t.strip() for t in options.tags if t.strip()]

    body = {
        "snippet": {
            "title": title,
            "description": description,
            "categoryId": options.category_id or "22",
        },
        "status": {
            "privacyStatus": options.privacy_status.value,
            "selfDeclaredMadeForKids": bool(options.made_for_kids),
        },
    }
    if tags:
        body["snippet"]["tags"] = tags

    media = MediaFileUpload(
        str(src),
        chunksize=CHUNK_SIZE_BYTES,
        resumable=True,
    )

    request = youtube.videos().insert(
        part="snippet,status",
        body=body,
        media_body=media,
    )

    response = None
    retry_count = 0

    while response is None:
        if cancel_event and cancel_event.is_set():
            raise YouTubeUploadCancelled("已取消 YouTube 上傳")

        try:
            status, response = request.next_chunk()
            if status is not None and progress_callback:
                pct = min(99.5, status.progress() * 100.0)
                progress_callback(pct, "上傳 YouTube 中")
            retry_count = 0
        except HttpError as err:
            if err.resp is not None and err.resp.status in RETRIABLE_STATUS_CODES:
                retry_count += 1
                if retry_count > MAX_RETRIES:
                    raise YouTubeUploadError(f"YouTube 伺服器連續錯誤 ({err.resp.status})：{err}") from err
                sleep_seconds = min(30.0, (2**retry_count) + random.uniform(0, 1))
                time.sleep(sleep_seconds)
            else:
                raise YouTubeUploadError(f"YouTube API 錯誤：{err}") from err
        except YouTubeUploadCancelled:
            raise
        except Exception as exc:
            retry_count += 1
            if retry_count > MAX_RETRIES:
                raise YouTubeUploadError(f"上傳中斷：{exc}") from exc
            time.sleep(min(15.0, 2**retry_count))

    video_id = response.get("id", "")
    if not video_id:
        raise YouTubeUploadError("YouTube 回傳資料缺少影片 ID")

    if progress_callback:
        progress_callback(100.0, "上傳完成")

    return YouTubeUploadResult(
        video_id=video_id,
        url=f"https://www.youtube.com/watch?v={video_id}",
        title=title,
    )
