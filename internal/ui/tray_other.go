//go:build !windows

// Package ui is a no-op tray for headless / non-Windows builds.
package ui

// Tray no-op implementation.
type Tray struct{ Actions chan string }

// NewTray returns an inert tray.
func NewTray() *Tray { return &Tray{Actions: make(chan string, 8)} }

// UpdateTip is a no-op.
func (t *Tray) UpdateTip(string) {}

// Quit is a no-op.
func (t *Tray) Quit() {}
