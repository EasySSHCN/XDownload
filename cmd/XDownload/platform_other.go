//go:build !windows

package main

import (
	"fmt"
	"os"
)

// guiError prints to stderr: no desktop message box exists on these targets.
// On Android the shell redirects the engine's stderr into engine.log, so the
// text is still observable via the app's private files dir.
func guiError(msg string) {
	fmt.Fprintln(os.Stderr, "XDownload: "+msg)
}

// guiFatal prints to stderr and exits (same exit code as the Windows variant).
func guiFatal(msg string) {
	fmt.Fprintln(os.Stderr, "XDownload 启动失败："+msg)
	os.Exit(1)
}

// selfUpdateSupported is false outside Windows: the updater ships Windows
// executables and swaps the running exe in place. On Android the engine sits
// in nativeLibraryDir (read-only, APK-managed, noexec elsewhere), so updates
// arrive as a new APK; CheckUpdate/UpdateNow are short-circuited to avoid
// downloading a desktop package into the app's data dir.
func selfUpdateSupported() bool { return false }
