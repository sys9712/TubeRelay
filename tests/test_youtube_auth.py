"""Tests for multi-account YouTube OAuth manager."""

from pathlib import Path

import pytest

from media_transfer.config import ConfigManager
from media_transfer.core.youtube_auth import YouTubeAccountManager, YouTubeAuthError
from media_transfer.models import YouTubeAccount


def test_multi_account_crud_and_default_switching(tmp_path: Path) -> None:
    cfg = ConfigManager(base_dir=tmp_path)
    mgr = YouTubeAccountManager(cfg)

    acc1 = YouTubeAccount("id1", "UC1", "Channel One", "主帳", "id1.json", is_default=True)
    acc2 = YouTubeAccount("id2", "UC2", "Channel Two", "副帳", "id2.json", is_default=False)
    mgr._save_accounts([acc1, acc2])
    (cfg.tokens_dir / "id1.json").write_text("{}", encoding="utf-8")
    (cfg.tokens_dir / "id2.json").write_text("{}", encoding="utf-8")

    assert len(mgr.list_accounts()) == 2
    assert mgr.get_default_account().account_id == "id1"

    mgr.set_default_account("id2")
    assert mgr.get_default_account().account_id == "id2"

    mgr.rename_account("id2", "工作頻道")
    assert mgr.get_account("id2").custom_label == "工作頻道"

    # Removing default promotes remaining account to default and deletes token file
    mgr.remove_account("id2")
    assert not (cfg.tokens_dir / "id2.json").exists()
    remaining = mgr.list_accounts()
    assert len(remaining) == 1
    assert remaining[0].account_id == "id1"
    assert remaining[0].is_default is True


def test_authorize_fails_without_valid_client_secrets(tmp_path: Path) -> None:
    cfg = ConfigManager(base_dir=tmp_path)
    mgr = YouTubeAccountManager(cfg)
    with pytest.raises(YouTubeAuthError):
        mgr.authorize_account(str(tmp_path / "missing.json"))


def test_browser_account_login_and_upload_dispatch(tmp_path: Path, monkeypatch) -> None:
    from media_transfer.core import youtube_auth, youtube_uploader
    from media_transfer.models import UploadOptions

    cfg = ConfigManager(base_dir=tmp_path)
    mgr = YouTubeAccountManager(cfg)

    def fake_login(profile_dir: str, configured_browser: str = ""):
        Path(profile_dir).mkdir(parents=True, exist_ok=True)
        (Path(profile_dir) / "Cookies").write_text("session", encoding="utf-8")
        return "UCbrowser123", "My Browser Channel"

    monkeypatch.setattr(youtube_auth, "login_youtube_studio_profile", fake_login)

    acc = mgr.authorize_browser_account(custom_label="免API主帳")
    assert acc.auth_mode == "browser"
    assert acc.channel_id == "UCbrowser123"
    assert mgr.has_valid_token_file(acc) is True

    fake_video = tmp_path / "clip.mp4"
    fake_video.write_bytes(b"mp4")

    called = {}

    def fake_browser_upload(**kwargs):
        called.update(kwargs)
        return "vid98765432", "https://www.youtube.com/watch?v=vid98765432", "My Clip"

    monkeypatch.setattr(youtube_uploader, "upload_video_via_browser", fake_browser_upload)

    res = youtube_uploader.upload_video_to_youtube(
        account_manager=mgr,
        video_path=str(fake_video),
        options=UploadOptions(enabled=True, account_id=acc.account_id, title_override="My Clip"),
    )
    assert res.video_id == "vid98765432"
    assert called["channel_id"] == "UCbrowser123"

    # Removing browser account cleans up its profile directory
    prof_path = mgr.profile_path_for(acc)
    assert prof_path.exists()
    mgr.remove_account(acc.account_id)
    assert not prof_path.exists()


def test_browser_login_preserves_session_on_close_after_cookies(tmp_path: Path, monkeypatch) -> None:
    from media_transfer.core import youtube_browser_uploader as ybu

    class FakePage:
        def __init__(self) -> None:
            self.closed = False
            self.url = "https://studio.youtube.com/"
            self._polls = 0

        def goto(self, url: str, **_kw) -> None:
            self.url = url

        def is_closed(self) -> bool:
            self._polls += 1
            if self._polls >= 2:
                self.closed = True
            return self.closed

        def evaluate(self, _js: str):
            return {"cid": "UCfallback999", "title": "測試頻道"}

        def title(self) -> str:
            return "測試頻道 - YouTube Studio"

    class FakeContext:
        def __init__(self) -> None:
            self.pages = [FakePage()]

        def cookies(self):
            return [{"name": "SAPISID", "domain": ".youtube.com", "value": "abc"}]

        def close(self) -> None:
            pass

    class FakePlaywrightCM:
        def __enter__(self):
            return object()

        def __exit__(self, *_a):
            return False

    monkeypatch.setattr("playwright.sync_api.sync_playwright", lambda: FakePlaywrightCM())
    monkeypatch.setattr(ybu, "_launch_persistent_browser", lambda *_a, **_kw: FakeContext())
    monkeypatch.setattr(ybu.time, "sleep", lambda _s: None)

    cid, title = ybu.login_youtube_studio_profile(str(tmp_path / "prof"))
    assert cid == "UCfallback999"
    assert title == "測試頻道"
