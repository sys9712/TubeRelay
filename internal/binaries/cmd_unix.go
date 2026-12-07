//go:build !windows

// 檔案用途：Linux / macOS 平台的子行程視窗隱藏實作（條件編譯檔）。
// 運作方式：透過 Go build tag `//go:build !windows` 僅在非 Windows 系統編譯；
//          Unix 系作業系統執行背景 CLI 工具（yt-dlp / ffmpeg）本來就不會彈出命令提示字元黑框，
//          因此 HideWindow 為空實作（no-op）。
package binaries

import "os/exec"

// HideWindow 在 Linux 與 macOS 平台上無需額外處理。
func HideWindow(_ *exec.Cmd) {}
