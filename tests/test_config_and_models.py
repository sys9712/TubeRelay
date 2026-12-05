"""Tests for configuration persistence and data models."""

from pathlib import Path

from media_transfer.config import AppSettings, ConfigManager
from media_transfer.models import OutputFormat, PrivacyStatus, YouTubeAccount


def test_config_roundtrip(tmp_path: Path) -> None:
    cfg = ConfigManager(base_dir=tmp_path)
    settings = cfg.load_settings()
    assert settings.max_concurrent_tasks == 2
    assert settings.output_dir

    settings.output_dir = str(tmp_path / "downloads")
    settings.max_concurrent_tasks = 4
    settings.cookies_browser = "chrome"
    settings.default_privacy = "unlisted"
    cfg.save_settings(settings)

    reloaded = cfg.load_settings()
    assert reloaded.output_dir == str(tmp_path / "downloads")
    assert reloaded.max_concurrent_tasks == 4
    assert reloaded.cookies_browser == "chrome"
    assert reloaded.default_privacy == "unlisted"


def test_output_format_properties() -> None:
    assert OutputFormat.MP4_BEST.extension == "mp4"
    assert not OutputFormat.MP4_BEST.is_audio_only
    assert OutputFormat.MP3_320.extension == "mp3"
    assert OutputFormat.MP3_320.is_audio_only
    assert OutputFormat.M4A_256.extension == "m4a"
    assert OutputFormat.M4A_256.is_audio_only
    assert OutputFormat.MKV_BEST.extension == "mkv"
    assert PrivacyStatus.PRIVATE.value == "private"


def test_youtube_account_serialization() -> None:
    acc = YouTubeAccount(
        account_id="acc1",
        channel_id="UC12345",
        channel_title="Main Channel",
        custom_label="主頻道",
        token_filename="acc1.json",
        is_default=True,
        auth_mode="api",
    )
    assert acc.display_name == "[API] 主頻道 (Main Channel)"
    restored = YouTubeAccount.from_dict(acc.to_dict())
    assert restored == acc

    browser_acc = YouTubeAccount(
        account_id="acc2",
        channel_id="UC99999",
        channel_title="Studio Channel",
        custom_label="免API帳",
        auth_mode="browser",
        profile_dir="/tmp/prof2",
    )
    assert browser_acc.display_name == "[瀏覽器] 免API帳 (Studio Channel)"
    assert YouTubeAccount.from_dict(browser_acc.to_dict()) == browser_acc
