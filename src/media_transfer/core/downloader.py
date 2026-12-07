"""yt-dlp downloader service with progress callbacks, live logging, format selection, and cancellation."""

from __future__ import annotations

import re
import threading
from dataclasses import dataclass
from pathlib import Path
from typing import Callable, Optional

import yt_dlp

from media_transfer.core.binary_resolver import find_ffmpeg
from media_transfer.models import OutputFormat

_ANSI_RE = re.compile(r"\x1b\[[0-9;]*m")
_PCT_RE = re.compile(r"(\d+(?:\.\d+)?)%")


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


class _YdlLogger:
    """Forwards yt-dlp messages to the UI activity log without swallowing errors."""

    def __init__(self, log_callback: Optional[Callable[[str], None]] = None) -> None:
        self._log_callback = log_callback
        self.last_error: str = ""

    def _emit(self, prefix: str, msg: str) -> None:
        clean = _ANSI_RE.sub("", str(msg)).strip()
        if not clean:
            return
        if self._log_callback:
            self._log_callback(f"{prefix}{clean}")

    def debug(self, msg: str) -> None:
        clean = _ANSI_RE.sub("", str(msg)).strip()
        if clean.startswith("[download]") or clean.startswith("[info]") or clean.startswith("[ExtractAudio]") or clean.startswith("[Merger]"):
            return
        if clean.startswith("["):
            self._emit("", clean)

    def info(self, msg: str) -> None:
        self._emit("", msg)

    def warning(self, msg: str) -> None:
        self._emit("[警告] ", msg)

    def error(self, msg: str) -> None:
        clean = _ANSI_RE.sub("", str(msg)).strip()
        self.last_error = clean
        self._emit("[錯誤] ", clean)


def _format_bytes(num_bytes: Optional[float]) -> str:
    if not num_bytes or num_bytes <= 0:
        return ""
    if num_bytes >= 1024 * 1024 * 1024:
        return f"{num_bytes / (1024 ** 3):.2f} GB"
    if num_bytes >= 1024 * 1024:
        return f"{num_bytes / (1024 ** 2):.1f} MB"
    if num_bytes >= 1024:
        return f"{num_bytes / 1024:.1f} KB"
    return f"{num_bytes:.0f} B"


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


def _compute_progress_percent(d: dict) -> float:
    """Calculate download percentage from bytes, HLS/DASH fragments, or _percent_str."""
    total = d.get("total_bytes") or d.get("total_bytes_estimate") or 0
    downloaded = d.get("downloaded_bytes") or 0
    if total > 0 and downloaded >= 0:
        return min(99.0, (downloaded / total) * 100.0)

    frag_idx = d.get("fragment_index")
    frag_cnt = d.get("fragment_count")
    if frag_idx is not None and frag_cnt and frag_cnt > 0:
        return min(99.0, (float(frag_idx) / float(frag_cnt)) * 100.0)

    pct_str = _ANSI_RE.sub("", str(d.get("_percent_str") or ""))
    m = _PCT_RE.search(pct_str)
    if m:
        return min(99.0, float(m.group(1)))

    return 0.0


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
        "no_warnings": False,
        "noprogress": True,
        "restrictfilenames": False,
        "windowsfilenames": True,
        "concurrent_fragment_downloads": 4,
        "retries": 3,
        "fragment_retries": 3,
        "socket_timeout": 30,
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
    log_callback: Optional[Callable[[str], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> DownloadResult:
    """Download video/audio with yt-dlp and return final file path and metadata.

    progress_callback(percent, speed_text, eta_text, phase)
    """
    final_files: list[str] = []
    logger = _YdlLogger(log_callback)

    def _progress_hook(d: dict) -> None:
        if cancel_event and cancel_event.is_set():
            raise DownloadCancelled("使用者已取消下載")

        status = d.get("status")
        if status == "downloading":
            pct = _compute_progress_percent(d)
            speed = _format_speed(d.get("speed"))
            if not speed:
                dl_bytes = _format_bytes(d.get("downloaded_bytes"))
                if dl_bytes:
                    speed = f"已下載 {dl_bytes}"
            eta = _format_eta(d.get("eta"))
            if progress_callback:
                progress_callback(pct, speed, eta, "downloading")
        elif status == "finished":
            filename = d.get("filename")
            if filename:
                final_files.append(filename)
            if progress_callback:
                progress_callback(99.5, "合併 / 後處理中", "", "converting")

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
    opts["logger"] = logger
    opts["progress_hooks"] = [_progress_hook]
    opts["postprocessor_hooks"] = [_postprocessor_hook]

    if log_callback:
        log_callback(f"開始解析網址：{url}")
    if progress_callback:
        progress_callback(0.0, "正在解析網址...", "", "downloading")

    try:
        with yt_dlp.YoutubeDL(opts) as ydl:
            info = ydl.extract_info(url, download=True)
            if info is None:
                raise DownloadError(logger.last_error or "無法取得影音資訊")

            title = info.get("title") or "未命名影音"
            description = info.get("description") or ""
            uploader = info.get("uploader") or ""

            resolved_path = ""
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

            if log_callback:
                log_callback(f"下載完成：{title} -> {resolved_path}")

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
        err_detail = logger.last_error or str(exc)
        raise DownloadError(f"下載失敗：{err_detail}") from exc
