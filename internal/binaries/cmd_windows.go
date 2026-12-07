//go:build windows

// 檔案用途：Windows 平台的子行程視窗隱藏實作（條件編譯檔）。
// 運作方式：透過 Go build tag `//go:build windows` 僅在編譯 Windows 執行檔時生效，
//          為外部命令（yt-dlp / ffmpeg / ffprobe）設定 Win32 CREATE_NO_WINDOW 旗標，
//          避免桌面程式在背景執行下載或轉檔時一直閃出黑色命令提示字元（cmd.exe）視窗。
package binaries

import (
	"os/exec"
	"syscall"
)

// HideWindow 設定 Windows 子行程隱藏主控台視窗旗標。
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // Win32 API: CREATE_NO_WINDOW
	}
}
