"""Thread-safe task queue manager coordinating download, conversion, and YouTube upload."""

from __future__ import annotations

import threading
from concurrent.futures import Future, ThreadPoolExecutor
from pathlib import Path
from typing import Callable, Optional

from media_transfer.config import AppSettings
from media_transfer.core.converter import (
    ConversionCancelled,
    convert_media,
    wrap_audio_as_mp4_for_youtube,
)
from media_transfer.core.downloader import DownloadCancelled, download_media
from media_transfer.core.youtube_auth import YouTubeAccountManager
from media_transfer.core.youtube_uploader import (
    YouTubeUploadCancelled,
    upload_video_to_youtube,
)
from media_transfer.models import MediaTask, OutputFormat, TaskStatus

TaskListener = Callable[[MediaTask], None]
LogListener = Callable[[str], None]


class TaskQueueManager:
    """Runs queued MediaTask items concurrently in background worker threads."""

    def __init__(
        self,
        settings_provider: Callable[[], AppSettings],
        account_manager: YouTubeAccountManager,
        on_task_updated: Optional[TaskListener] = None,
        on_log: Optional[LogListener] = None,
    ) -> None:
        self._settings_provider = settings_provider
        self._account_manager = account_manager
        self._on_task_updated = on_task_updated
        self._on_log = on_log
        self._lock = threading.RLock()
        self._tasks: dict[str, MediaTask] = {}
        self._task_order: list[str] = []
        self._cancel_events: dict[str, threading.Event] = {}
        self._futures: dict[str, Future] = {}

        max_workers = max(1, min(8, settings_provider().max_concurrent_tasks))
        self._executor = ThreadPoolExecutor(max_workers=max_workers, thread_name_prefix="media-worker")

    def list_tasks(self) -> list[MediaTask]:
        with self._lock:
            return [self._tasks[tid] for tid in self._task_order if tid in self._tasks]

    def get_task(self, task_id: str) -> Optional[MediaTask]:
        with self._lock:
            return self._tasks.get(task_id)

    def enqueue(self, task: MediaTask) -> MediaTask:
        with self._lock:
            self._tasks[task.task_id] = task
            self._task_order.append(task.task_id)
            cancel_event = threading.Event()
            self._cancel_events[task.task_id] = cancel_event
            self._notify(task)
            fut = self._executor.submit(self._run_task, task.task_id, cancel_event)
            self._futures[task.task_id] = fut
        return task

    def cancel_task(self, task_id: str) -> None:
        with self._lock:
            ev = self._cancel_events.get(task_id)
            task = self._tasks.get(task_id)
            if ev:
                ev.set()
            if task and task.status == TaskStatus.QUEUED:
                task.status = TaskStatus.CANCELLED
                task.error_message = "已取消"
                self._notify(task)

    def remove_finished_tasks(self) -> list[str]:
        removed: list[str] = []
        with self._lock:
            for tid in list(self._task_order):
                task = self._tasks.get(tid)
                if task and task.status in (
                    TaskStatus.COMPLETED,
                    TaskStatus.FAILED,
                    TaskStatus.CANCELLED,
                ):
                    self._task_order.remove(tid)
                    self._tasks.pop(tid, None)
                    self._cancel_events.pop(tid, None)
                    self._futures.pop(tid, None)
                    removed.append(tid)
        return removed

    def shutdown(self) -> None:
        with self._lock:
            for ev in self._cancel_events.values():
                ev.set()
        self._executor.shutdown(wait=False, cancel_futures=True)

    def _notify(self, task: MediaTask) -> None:
        if self._on_task_updated:
            self._on_task_updated(task)

    def _log(self, msg: str) -> None:
        if self._on_log:
            self._on_log(msg)

    def _run_task(self, task_id: str, cancel_event: threading.Event) -> None:
        task = self.get_task(task_id)
        if task is None:
            return
        if cancel_event.is_set():
            task.status = TaskStatus.CANCELLED
            self._notify(task)
            return

        settings = self._settings_provider()
        try:
            description = ""
            if task.source_local_file:
                # Local file conversion / upload task
                src = Path(task.source_local_file)
                task.title = task.title or src.stem
                if task.output_format is not None and src.suffix.lstrip(".").lower() != task.output_format.extension:
                    task.status = TaskStatus.CONVERTING
                    task.progress = 0.0
                    self._notify(task)
                    self._log(f"開始轉檔：{src.name} -> {task.output_format.extension.upper()}")

                    def _conv_cb(pct: float, _phase: str) -> None:
                        task.progress = pct
                        self._notify(task)

                    task.output_path = convert_media(
                        input_path=str(src),
                        output_dir=task.output_dir,
                        target_format=task.output_format,
                        configured_ffmpeg=settings.ffmpeg_path,
                        progress_callback=_conv_cb,
                        cancel_event=cancel_event,
                    )
                else:
                    task.output_path = str(src)
            else:
                # Network download via yt-dlp
                task.status = TaskStatus.DOWNLOADING
                task.progress = 0.0
                task.speed_text = "正在解析網址..."
                self._notify(task)

                def _dl_cb(pct: float, speed: str, eta: str, phase: str) -> None:
                    task.progress = pct
                    task.speed_text = speed
                    task.eta_text = eta
                    if phase == "converting":
                        task.status = TaskStatus.CONVERTING
                    else:
                        task.status = TaskStatus.DOWNLOADING
                    self._notify(task)

                dl_result = download_media(
                    url=task.url,
                    output_dir=task.output_dir,
                    output_format=task.output_format,
                    ffmpeg_path=settings.ffmpeg_path,
                    cookies_browser=settings.cookies_browser,
                    cookies_file=settings.cookies_file,
                    write_thumbnail=task.upload_options.enabled and task.output_format.is_audio_only,
                    progress_callback=_dl_cb,
                    log_callback=self._log,
                    cancel_event=cancel_event,
                )
                task.title = dl_result.title
                task.output_path = dl_result.filepath
                task.thumbnail_path = dl_result.thumbnail_path
                description = dl_result.description
                task.speed_text = ""
                task.eta_text = ""
                self._notify(task)

            # Optional YouTube upload
            if task.upload_options.enabled:
                upload_file = task.output_path
                temp_wrapped_file = ""

                if Path(upload_file).suffix.lower() in (".mp3", ".m4a", ".wav", ".flac", ".ogg", ".opus"):
                    task.status = TaskStatus.CONVERTING
                    task.progress = 0.0
                    self._notify(task)
                    self._log(f"將純音訊封裝為 YouTube 相容 MP4：{Path(upload_file).name}")

                    def _wrap_cb(pct: float, _phase: str) -> None:
                        task.progress = pct
                        self._notify(task)

                    temp_wrapped_file = wrap_audio_as_mp4_for_youtube(
                        audio_path=upload_file,
                        thumbnail_path=task.thumbnail_path,
                        configured_ffmpeg=settings.ffmpeg_path,
                        progress_callback=_wrap_cb,
                        cancel_event=cancel_event,
                    )
                    upload_file = temp_wrapped_file

                task.status = TaskStatus.UPLOADING
                task.progress = 0.0
                task.speed_text = "上傳至 YouTube..."
                task.eta_text = ""
                self._notify(task)
                self._log(f"開始上傳 YouTube：{task.title or Path(upload_file).name}")

                def _up_cb(pct: float, _phase: str) -> None:
                    task.progress = pct
                    self._notify(task)

                up_result = upload_video_to_youtube(
                    account_manager=self._account_manager,
                    video_path=upload_file,
                    options=task.upload_options,
                    fallback_title=task.title,
                    fallback_description=description,
                    browser_executable_path=settings.browser_executable_path,
                    browser_headless=settings.browser_headless,
                    progress_callback=_up_cb,
                    log_callback=self._log,
                    cancel_event=cancel_event,
                )
                task.youtube_video_id = up_result.video_id
                task.youtube_url = up_result.url
                self._log(f"YouTube 上傳完成：{up_result.url}")

                if temp_wrapped_file:
                    Path(temp_wrapped_file).unlink(missing_ok=True)
                if not settings.keep_local_after_upload and not task.source_local_file:
                    Path(task.output_path).unlink(missing_ok=True)
            else:
                self._log("未勾選「下載完成後自動上傳至指定 YouTube 帳號」，已完成本機儲存（可點右側「上傳 YouTube」補傳）。")

            task.status = TaskStatus.COMPLETED
            task.progress = 100.0
            task.speed_text = ""
            task.eta_text = ""
            self._notify(task)
        except (DownloadCancelled, ConversionCancelled, YouTubeUploadCancelled):
            task.status = TaskStatus.CANCELLED
            task.error_message = "已取消"
            task.speed_text = ""
            task.eta_text = ""
            self._log(f"任務已取消：{task.title or task.url}")
            self._notify(task)
        except Exception as exc:
            task.status = TaskStatus.FAILED
            task.error_message = str(exc)
            task.speed_text = ""
            task.eta_text = ""
            self._log(f"[失敗] {task.title or task.url} -> {exc}")
            self._notify(task)
