"""yt-dlp downloader service with progress callbacks, format selection, and cancellation."""

from __future__ import annotations

import threading
from dataclasses import dataclass
from pathlib import Path
from typing import Callable, Optional

import yt_dlp

from media_transfer.core.binary_resolver import find_ffmpeg
from media_transfer.models import OutputFormat


class DownloadCancelled(RuntimeError):
    """Raised when a download is cancelled by the user."""


class DownloadError(RuntimeError):
    """Raised when yt-dlp fails to download."""


@dataclass
class DownloadResult:
    title: str
    filepath: str
    thumbnail_path: str = ""
    description: str = ""
    uploader: str = ""


def _format_speed(speed_bps: Optional[float]) -> str:
    if not speed_bps or speed_bps <= 0:
        return ""
    if speed_bps >= 1024 * 1024:
        return f"{speed_bps / (1024 * 1024):.2f} MB/s"
    if speed_bps >= 1024:
        return f"{speed_bps / 1024:.1f} KB/s"
    return f"{speed_bps:.0f} B/s"


def _format_eta(eta_seconds: Optional[float]) -> str:
    if eta_seconds is None or eta_seconds < 0:
        return ""
    total = int(eta_seconds)
    mins, secs = divmod(total, 60)
    hours, mins = divmod(mins, 60)
    if hours > 0:
        return f"{hours}:{mins:02d}:{secs:02d}"
    return f"{mins:02d}:{secs:02d}"


def build_ydl_options(
    output_dir: str,
    output_format: OutputFormat,
    ffmpeg_path: str = "",
    cookies_browser: str = "",
    cookies_file: str = "",
    write_thumbnail: bool = False,
) -> dict:
    """Build yt-dlp options dictionary for the chosen OutputFormat."""
    out_path = Path(output_dir)
    out_path.mkdir(parents=True, exist_ok=True)

    opts: dict = {
        "outtmpl": str(out_path / "%(title).120B [%(id)s].%(ext)s"),
        "noplaylist": True,
        "quiet": True,
        "no_warnings": True,
        "restrictfilenames": False,
        "windowsfilenames": True,
        "concurrent_fragment_downloads": 4,
        "retries": 3,
        "fragment_retries": 3,
    }

    resolved_ffmpeg = find_ffmpeg(ffmpeg_path)
    if resolved_ffmpeg:
        opts["ffmpeg_location"] = str(Path(resolved_ffmpeg).parent)

    if cookies_file and Path(cookies_file).is_file():
        opts["cookiefile"] = cookies_file
    elif cookies_browser:
        opts["cookiesfrombrowser"] = (cookies_browser.lower(),)

    if write_thumbnail:
        opts["writethumbnail"] = True

    if output_format == OutputFormat.MP4_BEST:
        opts["format"] = "bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/bv*+ba/b"
        opts["merge_output_format"] = "mp4"
    elif output_format == OutputFormat.MP4_1080P:
        opts["format"] = "bv*[height<=1080][ext=mp4]+ba[ext=m4a]/bv*[height<=1080]+ba/b[height<=1080]/b"
        opts["merge_output_format"] = "mp4"
    elif output_format == OutputFormat.MP4_720P:
        opts["format"] = "bv*[height<=720][ext=mp4]+ba[ext=m4a]/bv*[height<=720]+ba/b[height<=720]/b"
        opts["merge_output_format"] = "mp4"
    elif output_format == OutputFormat.MKV_BEST:
        opts["format"] = "bv*+ba/b"
        opts["merge_output_format"] = "mkv"
    elif output_format == OutputFormat.MP3_320:
        opts["format"] = "ba/b"
        opts["postprocessors"] = [
            {
                "key": "FFmpegExtractAudio",
                "preferredcodec": "mp3",
                "preferredquality": "320",
            }
        ]
    elif output_format == OutputFormat.M4A_256:
        opts["format"] = "ba[ext=m4a]/ba/b"
        opts["postprocessors"] = [
            {
                "key": "FFmpegExtractAudio",
                "preferredcodec": "m4a",
                "preferredquality": "256",
            }
        ]

    return opts


def download_media(
    url: str,
    output_dir: str,
    output_format: OutputFormat,
    ffmpeg_path: str = "",
    cookies_browser: str = "",
    cookies_file: str = "",
    write_thumbnail: bool = False,
    progress_callback: Optional[Callable[[float, str, str, str], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> DownloadResult:
    """Download video/audio with yt-dlp and return final file path and metadata.

    progress_callback(percent, speed_text, eta_text, phase)
    """
    final_files: list[str] = []

    def _progress_hook(d: dict) -> None:
        if cancel_event and cancel_event.is_set():
            raise DownloadCancelled("使用者已取消下載")

        status = d.get("status")
        if status == "downloading":
            total = d.get("total_bytes") or d.get("total_bytes_estimate") or 0
            downloaded = d.get("downloaded_bytes") or 0
            pct = (downloaded / total * 100.0) if total > 0 else 0.0
            speed = _format_speed(d.get("speed"))
            eta = _format_eta(d.get("eta"))
            if progress_callback:
                progress_callback(min(99.0, pct), speed, eta, "downloading")
        elif status == "finished":
            filename = d.get("filename")
            if filename:
                final_files.append(filename)
            if progress_callback:
                progress_callback(99.5, "", "", "converting")

    def _postprocessor_hook(d: dict) -> None:
        if cancel_event and cancel_event.is_set():
            raise DownloadCancelled("使用者已取消處理")
        if d.get("status") == "finished":
            filepath = d.get("info_dict", {}).get("filepath")
            if filepath:
                final_files.append(filepath)

    opts = build_ydl_options(
        output_dir=output_dir,
        output_format=output_format,
        ffmpeg_path=ffmpeg_path,
        cookies_browser=cookies_browser,
        cookies_file=cookies_file,
        write_thumbnail=write_thumbnail,
    )
    opts["progress_hooks"] = [_progress_hook]
    opts["postprocessor_hooks"] = [_postprocessor_hook]

    try:
        with yt_dlp.YoutubeDL(opts) as ydl:
            info = ydl.extract_info(url, download=True)
            if info is None:
                raise DownloadError("無法取得影音資訊")

            title = info.get("title") or "未命名影音"
            description = info.get("description") or ""
            uploader = info.get("uploader") or ""

            resolved_path = ""
            # Prefer requested_downloads filepath if present
            req_downloads = info.get("requested_downloads") or []
            for item in req_downloads:
                fp = item.get("filepath")
                if fp and Path(fp).is_file():
                    resolved_path = fp
                    break

            if not resolved_path and final_files:
                for fp in reversed(final_files):
                    if Path(fp).is_file():
                        resolved_path = fp
                        break

            if not resolved_path:
                expected = Path(ydl.prepare_filename(info))
                candidate = expected.with_suffix(f".{output_format.extension}")
                if candidate.is_file():
                    resolved_path = str(candidate)
                elif expected.is_file():
                    resolved_path = str(expected)

            if not resolved_path:
                raise DownloadError("下載完成但找不到輸出檔案")

            thumb_path = ""
            if write_thumbnail:
                base = Path(resolved_path).with_suffix("")
                for thumb_ext in (".jpg", ".jpeg", ".png", ".webp"):
                    t = Path(f"{base}{thumb_ext}")
                    if t.is_file():
                        thumb_path = str(t)
                        break

            return DownloadResult(
                title=title,
                filepath=resolved_path,
                thumbnail_path=thumb_path,
                description=description,
                uploader=uploader,
            )
    except DownloadCancelled:
        raise
    except Exception as exc:
        raise DownloadError(f"下載失敗：{exc}") from exc
