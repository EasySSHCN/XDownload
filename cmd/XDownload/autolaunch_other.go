//go:build !windows

package main

// autoLaunchEnabled reports false outside Windows: there is no HKCU Run key
// (or equivalent login-item) for these targets, and on Android the engine is
// started by the app shell, never by the OS at login.
func autoLaunchEnabled() bool { return false }

// setAutoLaunch silently accepts the request on non-Windows targets. The WebUI
// settings page posts the whole config (possibly with autolaunch=true) in one
// SaveConfig call; returning an error here would reject the entire save and
// drop the user's other changes, so the toggle is treated as a no-op instead.
func setAutoLaunch(bool, string) error { return nil }
