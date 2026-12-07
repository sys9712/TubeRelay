"""Browser-automated YouTube Studio login & uploader (no Google Cloud Console required).

Uses Playwright with a persistent per-account Chromium/Chrome/Edge profile directory so
multiple YouTube accounts can stay signed in locally without any external server or API quota.
"""

from __future__ import annotations

import platform
import re
import shutil
import threading
import time
from pathlib import Path
from typing import Callable, Optional

from media_transfer.models import PrivacyStatus, UploadOptions

CHANNEL_ID_RE = re.compile(r"studio\.youtube\.com/channel/([A-Za-z0-9_-]+)")
VIDEO_ID_RE = re.compile(r"(?:youtu\.be/|youtube\.com/watch\?v=|youtube\.com/shorts/)([A-Za-z0-9_-]{11})")
PERCENT_RE = re.compile(r"(\d{1,3})\s*%")


class BrowserUploadError(RuntimeError):
    """Raised when browser-based YouTube Studio login or upload fails."""


class BrowserUploadCancelled(RuntimeError):
    """Raised when a browser upload is cancelled by the user."""


def detect_system_chromium_executable(configured_path: str = "") -> Optional[str]:
    """Return an installed Chrome/Edge/Chromium executable path if available."""
    if configured_path:
        p = Path(configured_path).expanduser()
        if p.is_file():
            return str(p)

    system = platform.system()
    candidates: list[str] = []
    if system == "Windows":
        candidates = [
            r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
            r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
            r"C:\Program Files\Google\Chrome\Application\chrome.exe",
            r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
        ]
    elif system == "Darwin":
        candidates = [
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
            "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
            "/Applications/Chromium.app/Contents/MacOS/Chromium",
        ]
    else:
        for name in ("google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"):
            found = shutil.which(name)
            if found:
                return found

    for path_str in candidates:
        if Path(path_str).is_file():
            return path_str
    return None


def _launch_persistent_browser(
    playwright,
    profile_dir: str,
    headless: bool = False,
    configured_browser: str = "",
):
    """Launch a persistent browser context using system Chrome/Edge or Playwright Chromium."""
    Path(profile_dir).mkdir(parents=True, exist_ok=True)
    common_args = [
        "--disable-blink-features=AutomationControlled",
        "--no-first-run",
        "--no-default-browser-check",
    ]
    exe = detect_system_chromium_executable(configured_browser)
    launch_kwargs = {
        "user_data_dir": str(profile_dir),
        "headless": headless,
        "args": common_args,
        "viewport": {"width": 1280, "height": 860},
    }
    if exe:
        launch_kwargs["executable_path"] = exe
        return playwright.chromium.launch_persistent_context(**launch_kwargs)

    # Try Playwright named channels first, then bundled Chromium
    for channel in ("chrome", "msedge", None):
        try:
            kw = dict(launch_kwargs)
            if channel:
                kw["channel"] = channel
            return playwright.chromium.launch_persistent_context(**kw)
        except Exception:
            continue

    raise BrowserUploadError(
        "找不到可用的 Chrome / Edge / Chromium 瀏覽器。\n"
        "請安裝 Google Chrome 或 Microsoft Edge，或在「設定」中指定瀏覽器路徑，"
        "或執行 `playwright install chromium`。"
    )


AUTH_COOKIE_NAMES = {"SAPISID", "__Secure-3PAPISID", "LOGIN_INFO", "HSID", "SSID"}


def _has_youtube_auth_cookies(context) -> bool:
    """Return True if the browser context holds signed-in Google/YouTube session cookies."""
    try:
        cookies = context.cookies()
        for c in cookies:
            domain = (c.get("domain") or "").lower()
            name = c.get("name") or ""
            if ("youtube.com" in domain or "google.com" in domain) and name in AUTH_COOKIE_NAMES:
                return True
        return False
    except Exception:
        return False


def _extract_channel_from_page(page) -> tuple[str, str]:
    """Best-effort extraction of (channel_id, channel_title) from an open YouTube/Studio page."""
    channel_id = ""
    channel_title = ""
    try:
        url = page.url or ""
        m = CHANNEL_ID_RE.search(url)
        if m:
            channel_id = m.group(1)
    except Exception:
        return "", ""

    try:
        js_info = page.evaluate(
            """() => {
                let cid = "";
                let title = "";
                try {
                    if (window.ytcfg && typeof window.ytcfg.get === "function") {
                        cid = window.ytcfg.get("CHANNEL_ID") || window.ytcfg.get("DELEGATED_SESSION_ID") || "";
                    }
                } catch (e) {}
                try {
                    const el = document.querySelector("#entity-name, #channel-name, ytcp-entity-page #entity-name");
                    if (el && el.innerText) title = el.innerText.trim();
                } catch (e) {}
                return { cid, title };
            }"""
        )
        if isinstance(js_info, dict):
            if not channel_id and js_info.get("cid"):
                channel_id = str(js_info["cid"]).strip()
            if js_info.get("title"):
                channel_title = str(js_info["title"]).strip()
    except Exception:
        pass

    if not channel_title:
        try:
            raw_title = (page.title() or "").replace(" - YouTube Studio", "").replace(" - YouTube", "").strip()
            if raw_title and raw_title.lower() not in ("youtube", "youtube studio", "sign in", "登入"):
                channel_title = raw_title
        except Exception:
            pass

    return channel_id, channel_title


def login_youtube_studio_profile(
    profile_dir: str,
    configured_browser: str = "",
    timeout_seconds: int = 300,
) -> tuple[str, str]:
    """Open a real browser window to YouTube Studio so the user can log into a specific account.

    Detects login via channel URL, YouTube Studio DOM/ytcfg, or signed-in session cookies
    (including if the user closes the browser right after signing in).
    Returns (channel_id, channel_title).
    """
    try:
        from playwright.sync_api import sync_playwright
    except ImportError as exc:
        raise BrowserUploadError(
            "尚未安裝 Playwright 套件，請先執行 `pip install playwright`。"
        ) from exc

    with sync_playwright() as p:
        context = _launch_persistent_browser(
            p,
            profile_dir=profile_dir,
            headless=False,
            configured_browser=configured_browser,
        )
        saw_auth_cookies = False
        best_channel_id = ""
        best_channel_title = ""
        studio_logged_in_since: Optional[float] = None

        try:
            page = context.pages[0] if context.pages else context.new_page()
            try:
                page.goto("https://studio.youtube.com", wait_until="domcontentloaded", timeout=60_000)
            except Exception:
                # Even if initial navigation is interrupted by redirect, keep polling
                pass

            deadline = time.monotonic() + timeout_seconds

            while time.monotonic() < deadline:
                try:
                    open_pages = [pg for pg in context.pages if not pg.is_closed()]
                except Exception:
                    open_pages = []

                if not open_pages:
                    break

                if _has_youtube_auth_cookies(context):
                    saw_auth_cookies = True

                for pg in open_pages:
                    try:
                        url = pg.url or ""
                    except Exception:
                        continue

                    if "accounts.google.com" in url:
                        continue

                    cid, ctitle = _extract_channel_from_page(pg)
                    if cid:
                        best_channel_id = cid
                    if ctitle:
                        best_channel_title = ctitle

                    # Fast path: reached YouTube Studio channel URL
                    if "studio.youtube.com/channel/" in url and best_channel_id:
                        time.sleep(1.5)
                        cid2, ctitle2 = _extract_channel_from_page(pg)
                        best_channel_id = cid2 or best_channel_id
                        best_channel_title = ctitle2 or best_channel_title
                        return (
                            best_channel_id,
                            best_channel_title or f"YouTube 頻道 ({best_channel_id[:8]})",
                        )

                    # Secondary path: on studio.youtube.com (without /channel/ in URL) with auth cookies
                    if "studio.youtube.com" in url and saw_auth_cookies:
                        if studio_logged_in_since is None:
                            studio_logged_in_since = time.monotonic()
                        elif time.monotonic() - studio_logged_in_since >= 3.0:
                            return (
                                best_channel_id,
                                best_channel_title
                                or (f"YouTube 頻道 ({best_channel_id[:8]})" if best_channel_id else "YouTube 頻道"),
                            )

                time.sleep(1.0)

            # If user manually closed the browser window AFTER logging in, preserve the session!
            if saw_auth_cookies or best_channel_id:
                return (
                    best_channel_id,
                    best_channel_title
                    or (f"YouTube 頻道 ({best_channel_id[:8]})" if best_channel_id else "YouTube 帳號"),
                )

            raise BrowserUploadError(
                "尚未偵測到 YouTube 登入狀態（視窗已提前關閉或逾時）。\n"
                "請在開啟的瀏覽器中完成 Google 登入並進入 YouTube Studio 後再關閉視窗。"
            )
        finally:
            try:
                context.close()
            except Exception:
                pass


def upload_video_via_browser(
    profile_dir: str,
    channel_id: str,
    video_path: str,
    options: UploadOptions,
    fallback_title: str = "",
    fallback_description: str = "",
    configured_browser: str = "",
    headless: bool = False,
    progress_callback: Optional[Callable[[float, str], None]] = None,
    log_callback: Optional[Callable[[str], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> tuple[str, str, str]:
    """Upload a video directly through YouTube Studio web UI using the saved browser profile.

    Returns (video_id, video_url, title).
    """
    def _log(msg: str) -> None:
        if log_callback:
            log_callback(f"[YouTube 瀏覽器] {msg}")

    try:
        from playwright.sync_api import sync_playwright
    except ImportError as exc:
        raise BrowserUploadError(
            "尚未安裝 Playwright 套件，請先執行 `pip install playwright`。"
        ) from exc

    src = Path(video_path)
    if not src.is_file():
        raise BrowserUploadError(f"找不到要上傳的影片檔案：{video_path}")

    title = (options.title_override or fallback_title or src.stem).strip()[:100]
    description = (options.description or fallback_description or "").strip()[:5000]

    def _check_cancel() -> None:
        if cancel_event and cancel_event.is_set():
            raise BrowserUploadCancelled("已取消 YouTube 瀏覽器上傳")

    _log(f"啟動本機瀏覽器 Profile（headless={headless}）...")
    with sync_playwright() as p:
        context = _launch_persistent_browser(
            p,
            profile_dir=profile_dir,
            headless=headless,
            configured_browser=configured_browser,
        )
        try:
            page = context.pages[0] if context.pages else context.new_page()
            upload_url = (
                f"https://studio.youtube.com/channel/{channel_id}/videos/upload?d=ud"
                if channel_id
                else "https://studio.youtube.com"
            )
            _log(f"開啟 YouTube Studio：{upload_url}")
            if progress_callback:
                progress_callback(2.0, "開啟 YouTube Studio")
            page.goto(upload_url, wait_until="domcontentloaded", timeout=60_000)
            _check_cancel()

            # Wait for YouTube Studio SPA to load file input or #create-icon; handle identity verification cleanly
            wait_seconds = 20.0 if headless else 120.0
            deadline = time.monotonic() + wait_seconds
            notified_verify = False
            file_input = page.locator('input[type="file"][name="Filedata"], input[type="file"]').first
            while time.monotonic() < deadline:
                _check_cancel()
                current_url = (page.url or "").lower()
                needs_verify = "accounts.google.com" in current_url or "reauth" in current_url
                if not needs_verify:
                    try:
                        verify_loc = page.locator(
                            'text=/驗證您的身分|Verify it.?s you|確認這是您本人|Proceed to verify/i'
                        ).first
                        if verify_loc.count() > 0 and verify_loc.is_visible():
                            needs_verify = True
                    except Exception:
                        pass

                if needs_verify:
                    if headless:
                        raise BrowserUploadError(
                            "YouTube 要求「驗證您的身分」，無頭背景模式無法手動驗證。\n"
                            "請到「設定」取消勾選無頭模式再試一次，或改用「官方 API 模式」（完全免費、純背景上傳且不會跳身分驗證）。"
                        )
                    if not notified_verify:
                        _log("偵測到 YouTube「驗證您的身分」畫面，請在開啟的瀏覽器視窗完成驗證，完成後將自動繼續上傳...")
                        if progress_callback:
                            progress_callback(5.0, "等待您於瀏覽器完成身分驗證...")
                        notified_verify = True
                    time.sleep(1.5)
                    continue

                select_btn = page.locator(
                    '#select-files-button, ytcp-button#select-files-button, '
                    'button:has-text("選取檔案"), button:has-text("選擇檔案"), button:has-text("Select files")'
                ).first
                if (select_btn.count() > 0 and select_btn.is_visible()) or file_input.count() > 0:
                    break

                # Dismiss any first-time Studio welcome/intro dialog if shown
                for dismiss_sel in (
                    'ytcp-button#dismiss-button',
                    'button:has-text("繼續")',
                    'button:has-text("Continue")',
                ):
                    try:
                        d_btn = page.locator(dismiss_sel).first
                        if d_btn.count() > 0 and d_btn.is_visible():
                            d_btn.click(timeout=3_000)
                            time.sleep(0.6)
                    except Exception:
                        pass

                # Direct upload icon button (top right arrow icon on Studio dashboard)
                direct_upload = page.locator(
                    '#upload-icon, ytcp-icon-button#upload-icon, '
                    'button[aria-label*="上傳影片"], button[aria-label*="Upload videos"]'
                ).first
                if direct_upload.count() > 0 and direct_upload.is_visible():
                    _log("點擊「上傳影片」圖示...")
                    direct_upload.click(timeout=10_000)
                    time.sleep(1.2)
                    if select_btn.count() > 0 or file_input.count() > 0:
                        break

                # Create menu button ("建立" / "Create") -> "上傳影片" / "Upload videos"
                create_btn = page.locator(
                    '#create-icon, ytcp-button#create-icon, '
                    'button[aria-label="建立"], button[aria-label="Create"], '
                    'ytcp-button:has-text("建立"), ytcp-button:has-text("Create")'
                ).first
                if create_btn.count() > 0 and create_btn.is_visible():
                    _log("點擊「建立」→「上傳影片」...")
                    create_btn.click(timeout=10_000)
                    time.sleep(0.8)
                    upload_item = page.locator(
                        'tp-yt-paper-item:has-text("上傳影片"), '
                        'tp-yt-paper-item:has-text("Upload videos"), '
                        'tp-yt-paper-item[test-id="upload-beta"], '
                        '#text-item-0'
                    ).first
                    if upload_item.count() > 0:
                        upload_item.click(timeout=10_000)
                        time.sleep(1.2)
                        break
                time.sleep(0.8)

            # Submit file via #select-files-button file chooser first (handles Shadow DOM & lazy inputs),
            # falling back to direct input[type="file"]
            submitted = False
            select_btn = page.locator(
                '#select-files-button, ytcp-button#select-files-button, '
                'button:has-text("選取檔案"), button:has-text("選擇檔案"), button:has-text("Select files")'
            ).first
            if select_btn.count() > 0 and select_btn.is_visible():
                _log(f"點擊「選取檔案」並送出影片：{src.name}")
                try:
                    with page.expect_file_chooser(timeout=15_000) as fc_info:
                        select_btn.click(timeout=10_000)
                    fc_info.value.set_files(str(src))
                    submitted = True
                except Exception as fc_exc:
                    _log(f"FileChooser 方式未觸發，改用 input[type=file]：{fc_exc}")

            if not submitted:
                file_input = page.locator('input[type="file"][name="Filedata"], input[type="file"]').first
                try:
                    file_input.wait_for(state="attached", timeout=30_000)
                    _log(f"送出影片檔案：{src.name}")
                    file_input.set_input_files(str(src))
                except Exception as exc:
                    cur_url = page.url or ""
                    cur_title = ""
                    try:
                        cur_title = page.title() or ""
                    except Exception:
                        pass
                    raise BrowserUploadError(
                        f"找不到 YouTube Studio 上傳檔案欄位（目前頁面：{cur_title} | {cur_url}）。\n"
                        f"若為瀏覽器驗證或版面擋住，建議取消勾選無頭模式觀察畫面，或改用官方 API 模式。\n"
                        f"原始訊息：{exc}"
                    ) from exc
            if progress_callback:
                progress_callback(10.0, "已送出影片檔，等待詳情表單")

            # Wait for title editor to appear
            title_box = page.locator('#title-textarea #textbox[contenteditable="true"]').first
            title_box.wait_for(state="visible", timeout=60_000)
            _check_cancel()
            _log("填寫標題、說明與隱私權設定...")

            # Fill title
            title_box.click()
            page.keyboard.press("Control+A")
            page.keyboard.press("Meta+A")
            page.keyboard.type(title, delay=10)

            # Fill description
            if description:
                desc_box = page.locator('#description-textarea #textbox[contenteditable="true"]').first
                if desc_box.count() > 0:
                    desc_box.click()
                    page.keyboard.press("Control+A")
                    page.keyboard.press("Meta+A")
                    page.keyboard.type(description, delay=2)

            # Made for Kids radio button
            kids_name = (
                "VIDEO_MADE_FOR_KIDS_MFK"
                if options.made_for_kids
                else "VIDEO_MADE_FOR_KIDS_NOT_MFK"
            )
            kids_radio = page.locator(f'tp-yt-paper-radio-button[name="{kids_name}"]').first
            if kids_radio.count() > 0:
                kids_radio.click(timeout=10_000)

            # Tags (optional: expand Show More)
            tags = [t.strip() for t in options.tags if t.strip()]
            if tags:
                toggle_btn = page.locator("#toggle-button").first
                if toggle_btn.count() > 0:
                    try:
                        toggle_btn.click(timeout=5_000)
                        time.sleep(0.5)
                        tag_input = page.locator('#tags-container input[id="text-input"]').first
                        if tag_input.count() > 0:
                            tag_input.fill(",".join(tags))
                            page.keyboard.press("Enter")
                    except Exception:
                        pass

            # Advance through Next -> Next -> Next to Visibility step
            for _ in range(3):
                _check_cancel()
                next_btn = page.locator("#next-button").first
                next_btn.wait_for(state="visible", timeout=20_000)
                next_btn.click()
                time.sleep(0.9)

            # Select privacy status (PRIVATE / UNLISTED / PUBLIC)
            priv_map = {
                PrivacyStatus.PRIVATE: "PRIVATE",
                PrivacyStatus.UNLISTED: "UNLISTED",
                PrivacyStatus.PUBLIC: "PUBLIC",
            }
            priv_radio = page.locator(
                f'tp-yt-paper-radio-button[name="{priv_map[options.privacy_status]}"]'
            ).first
            priv_radio.wait_for(state="visible", timeout=20_000)
            priv_radio.click()

            # Monitor upload progress until finished uploading
            video_url = ""
            video_id = ""
            upload_deadline = time.monotonic() + 3600  # up to 1 hour for large videos
            while time.monotonic() < upload_deadline:
                _check_cancel()
                # Extract video link if already generated
                if not video_url:
                    link_loc = page.locator("a.style-scope.ytcp-video-info").first
                    if link_loc.count() > 0:
                        href = link_loc.get_attribute("href") or ""
                        m = VIDEO_ID_RE.search(href)
                        if m:
                            video_id = m.group(1)
                            video_url = f"https://www.youtube.com/watch?v={video_id}"

                # Check upload progress label
                progress_label = page.locator("span.progress-label").first
                label_text = ""
                if progress_label.count() > 0:
                    try:
                        label_text = (progress_label.inner_text(timeout=1500) or "").strip()
                    except Exception:
                        label_text = ""

                pct_match = PERCENT_RE.search(label_text)
                if pct_match:
                    pct = float(pct_match.group(1))
                    if progress_callback:
                        progress_callback(min(98.0, pct), f"瀏覽器上傳中 ({int(pct)}%)")

                lower = label_text.lower()
                # Upload phase is complete when Studio switches to processing / checks / complete
                done_signals = (
                    "checks complete",
                    "processing",
                    "upload complete",
                    "上傳完成",
                    "正在處理",
                    "檢查完成",
                    "已處理",
                    "sd",
                    "hd",
                )
                if any(sig in lower for sig in done_signals) and not ("uploading" in lower or "正在上傳" in lower):
                    break
                time.sleep(2.0)

            _check_cancel()
            done_btn = page.locator("#done-button").first
            done_btn.wait_for(state="visible", timeout=30_000)
            done_btn.click()
            time.sleep(3.0)

            if not video_url:
                # Try reading share link from post-publish dialog
                share_loc = page.locator('a[href*="youtu.be/"], a[href*="youtube.com/watch"]').first
                if share_loc.count() > 0:
                    href = share_loc.get_attribute("href") or ""
                    m = VIDEO_ID_RE.search(href)
                    if m:
                        video_id = m.group(1)
                        video_url = f"https://www.youtube.com/watch?v={video_id}"

            if progress_callback:
                progress_callback(100.0, "上傳完成")

            return video_id, video_url, title
        finally:
            try:
                context.close()
            except Exception:
                pass
