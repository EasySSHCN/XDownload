//go:build windows

package main

import "golang.org/x/sys/windows"

// acquireSingleInstance takes the session-scoped named mutex that guards
// "one XDownload per desktop session" (不依赖端口状态).
//
// existed=true means another instance already owns the mutex (CreateMutex
// returned ERROR_ALREADY_EXISTS); the caller then wakes the existing WebUI
// and exits, so no release is needed. existed=false makes this process the
// owner and release must be deferred; the kernel also drops the mutex when
// the process exits.
//
// Behaviour is byte-for-byte the pre-refactor inline CreateMutex/ReleaseMutex
// pair that lived in main.go.
func acquireSingleInstance() (release func(), existed bool) {
	mutexName, _ := windows.UTF16PtrFromString(`Local\XDownload.SingleInstance`)
	hMutex, errMutex := windows.CreateMutex(nil, false, mutexName)
	if errMutex != nil { // ERROR_ALREADY_EXISTS → 已有实例
		return func() {}, true
	}
	return func() { windows.ReleaseMutex(hMutex) }, false
}
