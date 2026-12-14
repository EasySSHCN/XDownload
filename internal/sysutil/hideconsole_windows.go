//go:build windows

// Package sysutil holds platform-neutral helpers whose implementation
// differs between Windows and the other build targets (android/linux/darwin).
package sysutil

import (
	"os/exec"
	"syscall"
)

// HideConsoleWindow makes a spawned child start without flashing a console
// window (CREATE_NO_WINDOW | HideWindow). Callers that previously assigned
// `cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}`
// call this instead; the flags are merged into any SysProcAttr already set.
func HideConsoleWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
}
