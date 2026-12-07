//go:build !windows

package binaries

import "os/exec"

// HideWindow is a no-op on Linux and macOS.
func HideWindow(_ *exec.Cmd) {}
