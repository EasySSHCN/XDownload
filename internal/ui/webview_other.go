//go:build !windows

// Package ui — no-op WebView for non-Windows builds.
package ui

type WebViewOptions struct {
	Title    string
	URL      string
	DataPath string
	Width    int
	Height   int
}

// OpenWebView always reports unavailable on non-Windows.
func OpenWebView(WebViewOptions) (func(), func(), bool) { return nil, nil, false }
