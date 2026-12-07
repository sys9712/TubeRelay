//go:build windows

package binaries

import (
	"os/exec"
	"syscall"
)

// HideWindow prevents console windows from flashing when spawning ffmpeg/yt-dlp on Windows.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
