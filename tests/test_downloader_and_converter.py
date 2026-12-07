"""Tests for yt-dlp option building and FFmpeg conversion / audio wrapping."""

import subprocess
from pathlib import Path

import pytest

from media_transfer.core.binary_resolver import find_ffmpeg
from media_transfer.core.converter import convert_media, wrap_audio_as_mp4_for_youtube
from media_transfer.core.downloader import build_ydl_options
from media_transfer.models import OutputFormat


def test_build_ydl_options_formats(tmp_path: Path) -> None:
    mp4_opts = build_ydl_options(str(tmp_path), OutputFormat.MP4_1080P, cookies_browser="chrome")
    assert mp4_opts["merge_output_format"] == "mp4"
    assert "1080" in mp4_opts["format"]
    assert mp4_opts["cookiesfrombrowser"] == ("chrome",)

    mp3_opts = build_ydl_options(str(tmp_path), OutputFormat.MP3_320, write_thumbnail=True)
    assert mp3_opts["postprocessors"][0]["preferredcodec"] == "mp3"
    assert mp3_opts["writethumbnail"] is True

    mkv_opts = build_ydl_options(str(tmp_path), OutputFormat.MKV_BEST)
    assert mkv_opts["merge_output_format"] == "mkv"
    assert mkv_opts["socket_timeout"] == 30


def test_compute_progress_percent_fallbacks() -> None:
    from media_transfer.core.downloader import _compute_progress_percent

    assert _compute_progress_percent({"downloaded_bytes": 50, "total_bytes": 100}) == 50.0
    assert _compute_progress_percent({"fragment_index": 5, "fragment_count": 20}) == 25.0
    assert _compute_progress_percent({"_percent_str": "\x1b[0;94m 62.5%\x1b[0m"}) == 62.5
    assert _compute_progress_percent({}) == 0.0


@pytest.mark.skipif(find_ffmpeg() is None, reason="ffmpeg not installed")
def test_real_ffmpeg_convert_and_wrap_audio(tmp_path: Path) -> None:
    ffmpeg = find_ffmpeg()
    assert ffmpeg is not None

    # Generate a 1-second synthetic test video with audio
    sample_mp4 = tmp_path / "sample.mp4"
    subprocess.run(
        [
            ffmpeg,
            "-y",
            "-f",
            "lavfi",
            "-i",
            "color=c=blue:s=320x240:d=1",
            "-f",
            "lavfi",
            "-i",
            "sine=frequency=440:duration=1",
            "-c:v",
            "libx264",
            "-c:a",
            "aac",
            "-shortest",
            str(sample_mp4),
        ],
        check=True,
        capture_output=True,
    )

    out_dir = tmp_path / "out"
    mp3_path = convert_media(str(sample_mp4), str(out_dir), OutputFormat.MP3_320)
    assert Path(mp3_path).is_file()
    assert Path(mp3_path).suffix == ".mp3"

    wrapped_mp4 = wrap_audio_as_mp4_for_youtube(mp3_path)
    assert Path(wrapped_mp4).is_file()
    assert Path(wrapped_mp4).suffix == ".mp4"
    assert Path(wrapped_mp4).stat().st_size > 0
