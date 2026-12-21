//go:build !cgo

package main

import (
	"fmt"
	"os"
)

// Stub used only for host-side `go build` / `go test` when cgo is disabled.
// The embeddable library (all xd_* C exports) is built with cgo, e.g.:
//
//	GOOS=android GOARCH=arm64 CGO_ENABLED=1 CC=<ndk>/clang \
//	  go build -buildmode=c-shared -o libxdengine.so ./cmd/xdengine
func main() {
	fmt.Fprintln(os.Stderr, "xdengine: built without cgo; build with -buildmode=c-shared and a C toolchain to produce the embeddable library")
}
