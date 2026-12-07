"""Cross-platform configuration and persistent settings management."""

from __future__ import annotations

import json
from dataclasses import asdict, dataclass
from pathlib import Path

from platformdirs import user_config_dir, user_downloads_dir

from media_transfer import APP_NAME


@dataclass
class AppSettings:
    output_dir: str = ""
    max_concurrent_tasks: int = 2
    ffmpeg_path: str = ""
    cookies_browser: str = ""  # "", "chrome", "edge", "firefox", "safari", "brave"
    cookies_file: str = ""
    client_secrets_path: str = ""
    default_privacy: str = "private"
    default_category_id: str = "22"
    default_tags: str = ""
    default_description: str = ""
    default_made_for_kids: bool = False
    keep_local_after_upload: bool = True
    auto_upload_default: bool = True
    browser_executable_path: str = ""
    browser_headless: bool = False

    def __post_init__(self) -> None:
        if not self.output_dir:
            self.output_dir = str(Path(user_downloads_dir()) / "TubeRelay")


class ConfigManager:
    """Stores application settings, OAuth client secrets, tokens, and browser profiles locally."""

    def __init__(self, base_dir: Path | None = None) -> None:
        self.base_dir = Path(base_dir) if base_dir else Path(user_config_dir(APP_NAME))
        self.tokens_dir = self.base_dir / "tokens"
        self.profiles_dir = self.base_dir / "browser_profiles"
        self.settings_file = self.base_dir / "settings.json"
        self.accounts_file = self.base_dir / "youtube_accounts.json"
        self.base_dir.mkdir(parents=True, exist_ok=True)
        self.tokens_dir.mkdir(parents=True, exist_ok=True)
        self.profiles_dir.mkdir(parents=True, exist_ok=True)

    def load_settings(self) -> AppSettings:
        if not self.settings_file.exists():
            settings = AppSettings()
            self.save_settings(settings)
            return settings
        try:
            raw = json.loads(self.settings_file.read_text(encoding="utf-8"))
            valid_keys = set(AppSettings.__dataclass_fields__.keys())
            filtered = {k: v for k, v in raw.items() if k in valid_keys}
            return AppSettings(**filtered)
        except Exception:
            return AppSettings()

    def save_settings(self, settings: AppSettings) -> None:
        self.base_dir.mkdir(parents=True, exist_ok=True)
        tmp = self.settings_file.with_suffix(".tmp")
        tmp.write_text(
            json.dumps(asdict(settings), ensure_ascii=False, indent=2),
            encoding="utf-8",
        )
        tmp.replace(self.settings_file)
