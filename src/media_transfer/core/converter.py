"""FFmpeg media conversion and audio-to-video wrapping for YouTube upload."""

from __future__ import annotations

import subprocess
import threading
from pathlib import Path
from typing import Callable, Optional

from media_transfer.core.binary_resolver import (
    find_ffmpeg,
    find_ffprobe,
    subprocess_no_window_kwargs,
)
from media_transfer.models import OutputFormat


class ConversionError(RuntimeError):
    """Raised when ffmpeg conversion fails."""


class ConversionCancelled(RuntimeError):
    """Raised when conversion is cancelled by the user."""


def probe_duration_seconds(input_path: str, configured_ffmpeg: str = "") -> float:
    """Probe media duration in seconds using ffprobe; returns 0.0 if unknown."""
    ffprobe = find_ffprobe(configured_ffmpeg)
    if not ffprobe:
        return 0.0
    cmd = [
        ffprobe,
        "-v",
        "error",
        "-show_entries",
        "format=duration",
        "-of",
        "default=noprint_wrappers=1:nokey=1",
        str(input_path),
    ]
    try:
        result = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            timeout=15,
            **subprocess_no_window_kwargs(),
        )
        if result.returncode == 0 and result.stdout.strip():
            return max(0.0, float(result.stdout.strip()))
    except Exception:
        pass
    return 0.0


def _run_ffmpeg_with_progress(
    cmd: list[str],
    total_duration: float,
    progress_callback: Optional[Callable[[float, str], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> None:
    """Execute an ffmpeg command with `-progress pipe:1` and report 0..100 progress."""
    full_cmd = [cmd[0], "-hide_banner", "-loglevel", "error", "-progress", "pipe:1", "-nostats", *cmd[1:]]
    proc = subprocess.Popen(
        full_cmd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        bufsize=1,
        **subprocess_no_window_kwargs(),
    )

    try:
        assert proc.stdout is not None
        for raw_line in proc.stdout:
            if cancel_event and cancel_event.is_set():
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                raise ConversionCancelled("轉檔已取消")

            line = raw_line.strip()
            if line.startswith("out_time_us=") and total_duration > 0:
                val = line.split("=", 1)[1]
                if val.isdigit():
                    elapsed = int(val) / 1_000_000.0
                    pct = min(99.5, (elapsed / total_duration) * 100.0)
                    if progress_callback:
                        progress_callback(pct, "轉檔中")
            elif line == "progress=end":
                if progress_callback:
                    progress_callback(100.0, "轉檔完成")

        stderr_output = proc.stderr.read() if proc.stderr else ""
        returncode = proc.wait()
        if cancel_event and cancel_event.is_set():
            raise ConversionCancelled("轉檔已取消")
        if returncode != 0:
            raise ConversionError(f"FFmpeg 轉檔失敗 (code {returncode}): {stderr_output.strip()}")
    finally:
        if proc.poll() is None:
            proc.kill()


def convert_media(
    input_path: str,
    output_dir: str,
    target_format: OutputFormat,
    configured_ffmpeg: str = "",
    progress_callback: Optional[Callable[[float, str], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> str:
    """Convert a local media file into the target OutputFormat (MP4/MKV/MP3/M4A)."""
    ffmpeg = find_ffmpeg(configured_ffmpeg)
    if not ffmpeg:
        raise ConversionError("找不到 ffmpeg，請先安裝 ffmpeg 或在設定中指定路徑。")

    src = Path(input_path)
    if not src.is_file():
        raise ConversionError(f"找不到來源檔案：{input_path}")

    out_dir = Path(output_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    ext = target_format.extension
    out_path = out_dir / f"{src.stem}.{ext}"
    if out_path.resolve() == src.resolve():
        out_path = out_dir / f"{src.stem}_converted.{ext}"

    total_duration = probe_duration_seconds(str(src), configured_ffmpeg)

    if target_format == OutputFormat.MP3_320:
        args = ["-y", "-i", str(src), "-vn", "-c:a", "libmp3lame", "-b:a", "320k", str(out_path)]
    elif target_format == OutputFormat.M4A_256:
        args = ["-y", "-i", str(src), "-vn", "-c:a", "aac", "-b:a", "256k", str(out_path)]
    elif target_format == OutputFormat.MKV_BEST:
        args = ["-y", "-i", str(src), "-c", "copy", str(out_path)]
    elif target_format == OutputFormat.MP4_1080P:
        args = [
            "-y",
            "-i",
            str(src),
            "-vf",
            "scale='min(1920,iw)':-2",
            "-c:v",
            "libx264",
            "-preset",
            "medium",
            "-crf",
            "20",
            "-c:a",
            "aac",
            "-b:a",
            "192k",
            "-movflags",
            "+faststart",
            str(out_path),
        ]
    elif target_format == OutputFormat.MP4_720P:
        args = [
            "-y",
            "-i",
            str(src),
            "-vf",
            "scale='min(1280,iw)':-2",
            "-c:v",
            "libx264",
            "-preset",
            "medium",
            "-crf",
            "21",
            "-c:a",
            "aac",
            "-b:a",
            "192k",
            "-movflags",
            "+faststart",
            str(out_path),
        ]
    else:  # MP4_BEST
        args = [
            "-y",
            "-i",
            str(src),
            "-c:v",
            "libx264",
            "-preset",
            "medium",
            "-crf",
            "19",
            "-c:a",
            "aac",
            "-b:a",
            "192k",
            "-movflags",
            "+faststart",
            str(out_path),
        ]

    _run_ffmpeg_with_progress(
        [ffmpeg, *args],
        total_duration=total_duration,
        progress_callback=progress_callback,
        cancel_event=cancel_event,
    )
    return str(out_path)


def wrap_audio_as_mp4_for_youtube(
    audio_path: str,
    thumbnail_path: str = "",
    configured_ffmpeg: str = "",
    progress_callback: Optional[Callable[[float, str], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> str:
    """Wrap an audio file (MP3/M4A) into an MP4 video so YouTube accepts the upload."""
    ffmpeg = find_ffmpeg(configured_ffmpeg)
    if not ffmpeg:
        raise ConversionError("找不到 ffmpeg，無法將音訊封裝為 YouTube 相容影片。")

    src = Path(audio_path)
    out_path = src.with_name(f"{src.stem}_youtube.mp4")
    total_duration = probe_duration_seconds(str(src), configured_ffmpeg)

    thumb = Path(thumbnail_path) if thumbnail_path else None
    if thumb and thumb.is_file():
        args = [
            "-y",
            "-loop",
            "1",
            "-i",
            str(thumb),
            "-i",
            str(src),
            "-vf",
            "scale=trunc(iw/2)*2:trunc(ih/2)*2",
            "-c:v",
            "libx264",
            "-tune",
            "stillimage",
            "-pix_fmt",
            "yuv420p",
            "-c:a",
            "aac",
            "-b:a",
            "192k",
            "-shortest",
            "-movflags",
            "+faststart",
            str(out_path),
        ]
    else:
        args = [
            "-y",
            "-f",
            "lavfi",
            "-i",
            "color=c=0x111827:s=1280x720:r=1",
            "-i",
            str(src),
            "-c:v",
            "libx264",
            "-tune",
            "stillimage",
            "-pix_fmt",
            "yuv420p",
            "-c:a",
            "aac",
            "-b:a",
            "192k",
            "-shortest",
            "-movflags",
            "+faststart",
            str(out_path),
        ]

    _run_ffmpeg_with_progress(
        [ffmpeg, *args],
        total_duration=total_duration,
        progress_callback=progress_callback,
        cancel_event=cancel_event,
    )
    return str(out_path)
