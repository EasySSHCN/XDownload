//go:build windows

// Package ui — WebView2 host window: embeds the WebUI in a native window
// (design §1.3 tech stack). Falls back silently when the WebView2 runtime
// is unavailable, in which case the caller should open the system browser.
package ui

import (
	"fmt"
	"unsafe"

	"github.com/jchv/go-webview2"
)

// WebViewOptions configures the host window.
type WebViewOptions struct {
	Title    string
	URL      string
	DataPath string
	Width    int
	Height   int
}

// LastWebViewError records why OpenWebView reported unavailable.
var LastWebViewError string

// OpenWebView creates a native WebView2 window. Returns nil funcs if the
// WebView2 runtime is unavailable — caller decides fallback policy.
func OpenWebView(opts WebViewOptions) (run func(), terminate func(), ok bool) {
	LastWebViewError = ""
	var w webview2.WebView
	func() {
		defer func() {
			if r := recover(); r != nil {
				LastWebViewError = fmt.Sprint(r)
			}
		}()
		w = webview2.NewWithOptions(webview2.WebViewOptions{
			Window:    unsafe.Pointer(nil),
			Debug:     false,
			AutoFocus: true,
			DataPath:  opts.DataPath,
		})
	}()
	if w == nil {
		if LastWebViewError == "" {
			LastWebViewError = "WebView2 runtime not installed or creation failed"
		}
		return nil, nil, false
	}
	w.SetTitle(opts.Title)
	w.SetSize(opts.Width, opts.Height, webview2.HintNone)
	w.Navigate(opts.URL)
	run = w.Run
	terminate = func() {
		w.Terminate()
	}
	return run, terminate, true
}

var _ = unsafe.Pointer(nil)
