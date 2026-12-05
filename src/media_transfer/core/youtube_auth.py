"""Multi-account YouTube credential manager supporting both Official OAuth API and Browser Profile modes."""

from __future__ import annotations

import json
import shutil
import uuid
from pathlib import Path
from typing import Optional

from google.auth.transport.requests import Request
from google.oauth2.credentials import Credentials
from google_auth_oauthlib.flow import InstalledAppFlow
from googleapiclient.discovery import build

from media_transfer.config import ConfigManager
from media_transfer.core.youtube_browser_uploader import (
    BrowserUploadError,
    login_youtube_studio_profile,
)
from media_transfer.models import YouTubeAccount

YOUTUBE_SCOPES = [
    "https://www.googleapis.com/auth/youtube.upload",
    "https://www.googleapis.com/auth/youtube.readonly",
]


class YouTubeAuthError(RuntimeError):
    """Raised when YouTube OAuth or browser login setup fails."""


class YouTubeAccountManager:
    """Manages multiple YouTube accounts (both Official OAuth API tokens and Browser Profiles)."""

    def __init__(self, config_manager: ConfigManager) -> None:
        self.config_manager = config_manager
        self.accounts_file = config_manager.accounts_file
        self.tokens_dir = config_manager.tokens_dir
        self.profiles_dir = config_manager.profiles_dir
        self.tokens_dir.mkdir(parents=True, exist_ok=True)
        self.profiles_dir.mkdir(parents=True, exist_ok=True)

    def list_accounts(self) -> list[YouTubeAccount]:
        if not self.accounts_file.exists():
            return []
        try:
            raw = json.loads(self.accounts_file.read_text(encoding="utf-8"))
            return [YouTubeAccount.from_dict(item) for item in raw]
        except Exception:
            return []

    def _save_accounts(self, accounts: list[YouTubeAccount]) -> None:
        self.accounts_file.parent.mkdir(parents=True, exist_ok=True)
        tmp = self.accounts_file.with_suffix(".tmp")
        tmp.write_text(
            json.dumps([acc.to_dict() for acc in accounts], ensure_ascii=False, indent=2),
            encoding="utf-8",
        )
        tmp.replace(self.accounts_file)

    def get_account(self, account_id: str) -> Optional[YouTubeAccount]:
        for acc in self.list_accounts():
            if acc.account_id == account_id:
                return acc
        return None

    def get_default_account(self) -> Optional[YouTubeAccount]:
        accounts = self.list_accounts()
        for acc in accounts:
            if acc.is_default:
                return acc
        return accounts[0] if accounts else None

    def set_default_account(self, account_id: str) -> None:
        accounts = self.list_accounts()
        found = False
        for acc in accounts:
            acc.is_default = acc.account_id == account_id
            if acc.is_default:
                found = True
        if not found:
            raise YouTubeAuthError(f"找不到帳號：{account_id}")
        self._save_accounts(accounts)

    def rename_account(self, account_id: str, custom_label: str) -> None:
        accounts = self.list_accounts()
        for acc in accounts:
            if acc.account_id == account_id:
                acc.custom_label = custom_label.strip()
                self._save_accounts(accounts)
                return
        raise YouTubeAuthError(f"找不到帳號：{account_id}")

    def remove_account(self, account_id: str) -> None:
        accounts = self.list_accounts()
        remaining: list[YouTubeAccount] = []
        removed: Optional[YouTubeAccount] = None
        for acc in accounts:
            if acc.account_id == account_id:
                removed = acc
            else:
                remaining.append(acc)

        if removed is not None:
            if removed.auth_mode == "browser":
                prof = self.profile_path_for(removed)
                if prof.exists():
                    shutil.rmtree(prof, ignore_errors=True)
            else:
                token_path = self.token_path_for(removed)
                if token_path.exists():
                    token_path.unlink(missing_ok=True)
            if removed.is_default and remaining:
                remaining[0].is_default = True
            self._save_accounts(remaining)

    def token_path_for(self, account: YouTubeAccount) -> Path:
        return self.tokens_dir / account.token_filename

    def profile_path_for(self, account: YouTubeAccount) -> Path:
        if account.profile_dir:
            return Path(account.profile_dir)
        return self.profiles_dir / account.account_id

    def has_valid_token_file(self, account: YouTubeAccount) -> bool:
        if account.auth_mode == "browser":
            prof = self.profile_path_for(account)
            return prof.is_dir() and any(prof.iterdir())
        return self.token_path_for(account).is_file()

    def authorize_browser_account(
        self,
        custom_label: str = "",
        existing_account_id: str = "",
        configured_browser: str = "",
    ) -> YouTubeAccount:
        """Open a real browser window to YouTube Studio so user logs in without Google Cloud Console."""
        accounts = self.list_accounts()
        target_account: Optional[YouTubeAccount] = None

        if existing_account_id:
            for acc in accounts:
                if acc.account_id == existing_account_id:
                    target_account = acc
                    break

        account_id = target_account.account_id if target_account else uuid.uuid4().hex[:12]
        profile_path = (
            self.profile_path_for(target_account)
            if target_account
            else (self.profiles_dir / account_id)
        )
        profile_path.mkdir(parents=True, exist_ok=True)

        try:
            channel_id, channel_title = login_youtube_studio_profile(
                profile_dir=str(profile_path),
                configured_browser=configured_browser,
            )
        except BrowserUploadError as exc:
            if target_account is None:
                shutil.rmtree(profile_path, ignore_errors=True)
            raise YouTubeAuthError(str(exc)) from exc

        if target_account is None:
            target_account = YouTubeAccount(
                account_id=account_id,
                channel_id=channel_id,
                channel_title=channel_title,
                custom_label=custom_label.strip(),
                token_filename="",
                is_default=len(accounts) == 0,
                auth_mode="browser",
                profile_dir=str(profile_path),
            )
            accounts.append(target_account)
        else:
            target_account.auth_mode = "browser"
            target_account.profile_dir = str(profile_path)
            target_account.channel_id = channel_id or target_account.channel_id
            target_account.channel_title = channel_title or target_account.channel_title
            if custom_label.strip():
                target_account.custom_label = custom_label.strip()

        self._save_accounts(accounts)
        return target_account

    def authorize_account(
        self,
        client_secrets_path: str,
        custom_label: str = "",
        existing_account_id: str = "",
    ) -> YouTubeAccount:
        """Run Google Desktop OAuth flow so the user can sign in to a specific YouTube account."""
        secrets_file = Path(client_secrets_path).expanduser()
        if not client_secrets_path or not secrets_file.is_file():
            raise YouTubeAuthError(
                "尚未設定有效的 Google OAuth client_secrets.json 憑證檔。\n"
                "請先在 Google Cloud Console 建立「電腦版應用程式」OAuth 憑證並匯入，\n"
                "或者直接改用「瀏覽器登入（免 Google Cloud）」模式。"
            )

        try:
            flow = InstalledAppFlow.from_client_secrets_file(
                str(secrets_file),
                scopes=YOUTUBE_SCOPES,
            )
            creds = flow.run_local_server(
                host="127.0.0.1",
                port=0,
                authorization_prompt_message="",
                success_message="YouTube 帳號授權成功！請關閉此分頁並回到「TubeRelay｜影流轉」應用程式。",
                open_browser=True,
                access_type="offline",
                prompt="select_account consent",
            )
        except Exception as exc:
            raise YouTubeAuthError(f"OAuth 登入授權失敗：{exc}") from exc

        channel_id, channel_title = self._fetch_channel_info(creds)

        accounts = self.list_accounts()
        target_account: Optional[YouTubeAccount] = None

        if existing_account_id:
            for acc in accounts:
                if acc.account_id == existing_account_id:
                    target_account = acc
                    break
        elif channel_id:
            for acc in accounts:
                if acc.channel_id == channel_id and acc.auth_mode == "api":
                    target_account = acc
                    break

        if target_account is None:
            account_id = uuid.uuid4().hex[:12]
            target_account = YouTubeAccount(
                account_id=account_id,
                channel_id=channel_id,
                channel_title=channel_title,
                custom_label=custom_label.strip(),
                token_filename=f"{account_id}.json",
                is_default=len(accounts) == 0,
                auth_mode="api",
            )
            accounts.append(target_account)
        else:
            target_account.auth_mode = "api"
            target_account.channel_id = channel_id or target_account.channel_id
            target_account.channel_title = channel_title or target_account.channel_title
            if custom_label.strip():
                target_account.custom_label = custom_label.strip()

        token_path = self.token_path_for(target_account)
        token_path.write_text(creds.to_json(), encoding="utf-8")
        self._save_accounts(accounts)
        return target_account

    @staticmethod
    def _fetch_channel_info(creds: Credentials) -> tuple[str, str]:
        try:
            youtube = build("youtube", "v3", credentials=creds, cache_discovery=False)
            resp = youtube.channels().list(part="snippet", mine=True).execute()
            items = resp.get("items") or []
            if items:
                channel_id = items[0].get("id", "")
                title = items[0].get("snippet", {}).get("title", "YouTube 頻道")
                return channel_id, title
        except Exception:
            pass
        return "", "未命名 YouTube 頻道"

    def get_credentials(self, account_id: str) -> Credentials:
        """Load and auto-refresh OAuth credentials for the specified API account."""
        account = self.get_account(account_id)
        if account is None:
            raise YouTubeAuthError("指定的 YouTube 帳號不存在，請先在「YouTube 帳號管理」新增帳號。")

        token_path = self.token_path_for(account)
        if not token_path.is_file():
            raise YouTubeAuthError(
                f"帳號「{account.display_name}」缺少授權 Token，請重新登入授權。"
            )

        creds = Credentials.from_authorized_user_file(str(token_path), YOUTUBE_SCOPES)
        if creds.expired and creds.refresh_token:
            try:
                creds.refresh(Request())
                token_path.write_text(creds.to_json(), encoding="utf-8")
            except Exception as exc:
                raise YouTubeAuthError(
                    f"帳號「{account.display_name}」授權已過期且自動續期失敗，請重新登入：{exc}"
                ) from exc

        if not creds.valid:
            raise YouTubeAuthError(
                f"帳號「{account.display_name}」的授權無效，請重新登入授權。"
            )
        return creds
