//go:build !windows

package main

// acquireSingleInstance is a no-op outside Windows.
//
// On Android the engine binary lives in applicationInfo.nativeLibraryDir and
// is spawned only by the Kotlin shell, which owns the single-instance rule
// (one engine process per app process, plus a stale-pid sweep before spawn).
// The RPC port scan in mainRun still guards against a stale engine holding
// 16800: it probes /ui/?probe=1 and exits with guiFatal if an instance is there.
func acquireSingleInstance() (release func(), existed bool) { return func() {}, false }
