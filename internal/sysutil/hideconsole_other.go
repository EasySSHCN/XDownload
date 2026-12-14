//go:build !windows

// Package sysutil holds platform-neutral helpers whose implementation
// differs between Windows and the other build targets (android/linux/darwin).
package sysutil

import "os/exec"

// HideConsoleWindow is a no-op outside Windows: children spawned from a
// non-Windows engine have no console-window concept to suppress.
func HideConsoleWindow(*exec.Cmd) {}
