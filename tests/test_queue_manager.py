"""Tests for TaskQueueManager download -> upload pipeline and cleanup."""

import threading
from pathlib import Path
from unittest.mock import patch

from media_transfer.config import AppSettings, ConfigManager
from media_transfer.core.downloader import DownloadResult
from media_transfer.core.queue_manager import TaskQueueManager
from media_transfer.core.youtube_auth import YouTubeAccountManager
from media_transfer.core.youtube_uploader import YouTubeUploadResult
from media_transfer.models import MediaTask, OutputFormat, TaskStatus, UploadOptions


def test_queue_download_and_auto_upload(tmp_path: Path) -> None:
    cfg = ConfigManager(base_dir=tmp_path / "cfg")
    acc_mgr = YouTubeAccountManager(cfg)
    settings = AppSettings(output_dir=str(tmp_path / "out"), max_concurrent_tasks=1)

    done_event = threading.Event()
    statuses: list[TaskStatus] = []

    def on_update(t: MediaTask) -> None:
        statuses.append(t.status)
        if t.status in (TaskStatus.COMPLETED, TaskStatus.FAILED):
            done_event.set()

    fake_video = tmp_path / "out" / "demo.mp4"
    fake_video.parent.mkdir(parents=True, exist_ok=True)
    fake_video.write_bytes(b"fake-mp4-data")

    qm = TaskQueueManager(
        settings_provider=lambda: settings,
        account_manager=acc_mgr,
        on_task_updated=on_update,
    )

    try:
        with (
            patch(
                "media_transfer.core.queue_manager.download_media",
                return_value=DownloadResult(title="Demo Video", filepath=str(fake_video)),
            ),
            patch(
                "media_transfer.core.queue_manager.upload_video_to_youtube",
                return_value=YouTubeUploadResult(
                    video_id="abc123XYZ",
                    url="https://www.youtube.com/watch?v=abc123XYZ",
                    title="Demo Video",
                ),
            ),
        ):
            task = MediaTask(
                url="https://example.com/watch?v=1",
                output_dir=str(tmp_path / "out"),
                output_format=OutputFormat.MP4_BEST,
                upload_options=UploadOptions(enabled=True, account_id="acc1"),
            )
            qm.enqueue(task)
            assert done_event.wait(timeout=5.0)
            assert task.status == TaskStatus.COMPLETED
            assert task.youtube_video_id == "abc123XYZ"
            assert TaskStatus.DOWNLOADING in statuses
            assert TaskStatus.UPLOADING in statuses

            removed = qm.remove_finished_tasks()
            assert task.task_id in removed
            assert qm.list_tasks() == []
    finally:
        qm.shutdown()
