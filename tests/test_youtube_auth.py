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
