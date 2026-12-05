"""Locate ffmpeg and ffprobe across Linux, macOS, and Windows 11."""

from __future__ import annotations

import os
import platform
import shutil
import subprocess
import sys
from pathlib import Path
from typing import Optional


def _exe_name(name: str) -> str:
    return f"{name}.exe" if platform.system() == "Windows" else name


def _extra_search_dirs() -> list[Path]:
    dirs: list[Path] = []
    # PyInstaller bundle directory
    meipass = getattr(sys, "_MEIPASS", None)
    if meipass:
        dirs.append(Path(meipass))
        dirs.append(Path(meipass) / "bin")
    # Adjacent to executable
    exe_dir = Path(sys.executable).resolve().parent
    dirs.append(exe_dir)
    dirs.append(exe_dir / "bin")

    system = platform.system()
    if system == "Darwin":
        dirs.extend([Path("/opt/homebrew/bin"), Path("/usr/local/bin")])
    elif system == "Windows":
        local_app = os.environ.get("LOCALAPPDATA", "")
        if local_app:
            dirs.append(Path(local_app) / "Microsoft" / "WinGet" / "Links")
        dirs.extend([Path("C:/ffmpeg/bin"), Path("C:/Program Files/ffmpeg/bin")])
    else:
        dirs.extend([Path("/usr/local/bin"), Path("/usr/bin")])
    return dirs


def find_binary(name: str, configured_path: str = "") -> Optional[str]:
    """Return absolute path to `ffmpeg` or `ffprobe`, or None if unavailable."""
    exe = _exe_name(name)

    if configured_path:
        p = Path(configured_path).expanduser()
        if p.is_file():
            if name == "ffprobe" and p.stem.lower() == "ffmpeg":
                sibling = p.with_name(exe)
                if sibling.is_file():
                    return str(sibling)
            elif p.name.lower() in (name, exe):
                return str(p)
        elif p.is_dir():
            candidate = p / exe
            if candidate.is_file():
                return str(candidate)

    for directory in _extra_search_dirs():
        candidate = directory / exe
        if candidate.is_file():
            return str(candidate)

    found = shutil.which(name)
    return found


def find_ffmpeg(configured_path: str = "") -> Optional[str]:
    return find_binary("ffmpeg", configured_path)


def find_ffprobe(configured_path: str = "") -> Optional[str]:
    return find_binary("ffprobe", configured_path)


def subprocess_no_window_kwargs() -> dict:
    """Prevent console window flashing on Windows when spawning ffmpeg/ffprobe."""
    if platform.system() == "Windows":
        creationflags = getattr(subprocess, "CREATE_NO_WINDOW", 0x08000000)
        return {"creationflags": creationflags}
    return {}
