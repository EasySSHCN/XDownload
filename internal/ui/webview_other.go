//go:build !windows

// Package ui — no-op WebView / native-window surface for non-Windows builds
// (Android engine runs --headless; the Kotlin shell owns the real WebView).
// Every symbol exported by webview_windows.go that main.go references has a
// stub here so the engine links on every target with identical semantics:
// "no native window" (hwnd 0, OpenWebView unavailable).
package ui

// WebViewOptions mirrors the Windows struct (field set must stay in sync).
type WebViewOptions struct {
	Title    string
	URL      string
	DataPath string
	Width    int
	Height   int
	Theme    string
}

// LastWebViewError records why OpenWebView reported unavailable.
var LastWebViewError = "native WebView2 window host is Windows-only"

// OpenWebView always reports unavailable on non-Windows.
func OpenWebView(WebViewOptions) (func(), func(), bool) { return nil, nil, false }

// LogfUI is the engine-side log sink the window host writes through.
var LogfUI = func(string, ...any) {}

// SetHostTheme: no host window to repaint.
func SetHostTheme(string) {}

// CurrentNativeHwnd: no native window → 0 (main.go's /native-titlebar then
// answers 409 "no native window", which is the correct contract).
func CurrentNativeHwnd() uintptr { return 0 }

// FindXDHostWindow: no XDHostWnd class exists on this target.
func FindXDHostWindow() uintptr { return 0 }

// NativeWakeWindow: nothing to bring to the foreground.
func NativeWakeWindow(uintptr) {}

// NativeMinimize / NativeToggleMaximize / NativeDrag: no-op (hwnd is always 0).
func NativeMinimize(uintptr)       {}
func NativeToggleMaximize(uintptr) {}
func NativeDrag(uintptr)           {}

// NativeIsZoomed: never zoomed (no window).
func NativeIsZoomed(uintptr) bool { return false }

// SaveWindowBoundsNow: no persisted window bounds on this target.
func SaveWindowBoundsNow() {}
