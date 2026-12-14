//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// guiError shows a Win32 MessageBox without exiting (guidance dialogs).
func guiError(msg string) {
	windows.MessageBox(windows.HWND(0), windows.StringToUTF16Ptr(msg),
		windows.StringToUTF16Ptr("XDownload"), windows.MB_OK|windows.MB_ICONINFORMATION)
}

// guiFatal shows a Win32 MessageBox (GUI subsystem has no console) and exits.
func guiFatal(msg string) {
	windows.MessageBox(windows.HWND(0), windows.StringToUTF16Ptr("XDownload 启动失败：\n"+msg),
		windows.StringToUTF16Ptr("XDownload"), windows.MB_OK|windows.MB_ICONERROR)
	os.Exit(1)
}

// selfUpdateSupported reports whether the in-app updater may replace the
// running executable in place (Windows exe self-replacement only).
func selfUpdateSupported() bool { return true }
