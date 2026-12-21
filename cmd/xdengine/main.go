// Command xdengine is the embeddable mobile engine (W-06 increment 1 +
// W-07 increment 1 host callbacks).
//
// Build as a shared library:
//
//	go build -buildmode=c-shared -o libxdengine.so ./cmd/xdengine
//
// It does not start the HTTP RPC server, tray, WebUI or self-update.  The
// exported C ABI (xd_abi_version, xd_create, xd_set_host_ops, xd_call,
// xd_subscribe, xd_unsubscribe, xd_destroy, xd_free) is a thin cgo wrapper
// over internal/engineffi and internal/enginefacade; see xd_engine.h.
package main

/*
#include <stdint.h>
#include <stddef.h>
#include <stdlib.h>
#include <string.h>

typedef uint64_t xd_handle;
typedef void (*xd_event_cb)(void* userdata, const char* event_json);

typedef struct xd_host_ops {
	void* userdata;
	int (*open_write)(void* ud, const char* target_ref, const char* rel_path,
	                  int64_t size_hint, int* out_fd, char* err, size_t errlen);
	int (*close_file)(void* ud, const char* target_ref, const char* rel_path,
	                  int fd, int commit, int64_t final_size);
	int (*delete_entry)(void* ud, const char* target_ref, const char* rel_path);
	int (*resolve_secret)(void* ud, const char* ref, const char* key,
	                      char* out_value, size_t out_len);
} xd_host_ops;

static inline void xd_invoke_cb(xd_event_cb cb, void* userdata, const char* event_json) {
	if (cb != NULL) {
		cb(userdata, event_json);
	}
}

static inline xd_host_ops* xd_host_ops_copy(const xd_host_ops* src) {
	if (src == NULL) {
		return NULL;
	}
	xd_host_ops* dst = (xd_host_ops*)malloc(sizeof(xd_host_ops));
	if (dst != NULL) {
		memcpy(dst, src, sizeof(xd_host_ops));
	}
	return dst;
}

static inline void xd_host_ops_free(xd_host_ops* p) {
	if (p != NULL) {
		free(p);
	}
}

static inline int xd_host_call_open_write(xd_host_ops* ops, const char* target_ref,
	const char* rel_path, int64_t size_hint, int* out_fd, char* err, size_t errlen) {
	if (ops == NULL || ops->open_write == NULL) {
		return -1;
	}
	return ops->open_write(ops->userdata, target_ref, rel_path, size_hint, out_fd, err, errlen);
}

static inline int xd_host_call_close_file(xd_host_ops* ops, const char* target_ref,
	const char* rel_path, int fd, int commit, int64_t final_size) {
	if (ops == NULL || ops->close_file == NULL) {
		return -1;
	}
	return ops->close_file(ops->userdata, target_ref, rel_path, fd, commit, final_size);
}

static inline int xd_host_call_delete_entry(xd_host_ops* ops, const char* target_ref,
	const char* rel_path) {
	if (ops == NULL || ops->delete_entry == NULL) {
		return -1;
	}
	return ops->delete_entry(ops->userdata, target_ref, rel_path);
}

static inline int xd_host_call_resolve_secret(xd_host_ops* ops, const char* ref,
	const char* key, char* out_value, size_t out_len) {
	if (ops == NULL || ops->resolve_secret == NULL) {
		return -1;
	}
	return ops->resolve_secret(ops->userdata, ref, key, out_value, out_len);
}
*/
import "C"

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/xdownload/xdownload/internal/enginefacade"
	"github.com/xdownload/xdownload/internal/engineffi"
)

//export xd_abi_version
func xd_abi_version() C.uint32_t {
	return C.uint32_t(engineffi.AbiVersion())
}

// configJSON is an optional JSON object: {"dataDir":"...","workDir":"...",
// "logLevel":"info"}.  Returns 0 on invalid config.
//
//export xd_create
func xd_create(configJSON *C.char) C.uint64_t {
	cfg := ""
	if configJSON != nil {
		cfg = C.GoString(configJSON)
	}
	return C.uint64_t(engineffi.Create(cfg))
}

// --- host ops bridge -----------------------------------------------------

var (
	hostOpsMu       sync.Mutex
	hostOpsByHandle = map[uint64][]*C.xd_host_ops{}
)

// cHostOps adapts the C function pointer table (copied into C memory by
// xd_set_host_ops) to enginefacade.HostOps.
type cHostOps struct {
	ops *C.xd_host_ops
}

func cStringBytes(buf []byte) string {
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

func (c *cHostOps) OpenWrite(targetRef, relPath string, sizeHint int64) (int, error) {
	ct := C.CString(targetRef)
	defer C.free(unsafe.Pointer(ct))
	cp := C.CString(relPath)
	defer C.free(unsafe.Pointer(cp))
	var outFD C.int
	errBuf := make([]byte, enginefacade.HostErrMaxBytes)
	rc := C.xd_host_call_open_write(c.ops, ct, cp, C.int64_t(sizeHint), &outFD,
		(*C.char)(unsafe.Pointer(&errBuf[0])), C.size_t(len(errBuf)))
	if rc == 0 {
		if outFD < 0 {
			return -1, enginefacade.NewError(enginefacade.ErrInternal, "open_write returned a negative fd")
		}
		return int(outFD), nil
	}
	msg := cStringBytes(errBuf)
	if msg == "" {
		msg = fmt.Sprintf("host open_write rc=%d", int(rc))
	}
	return -1, enginefacade.NewHostError(msg)
}

func (c *cHostOps) CloseFile(targetRef, relPath string, fd int, commit bool, finalSize int64) error {
	ct := C.CString(targetRef)
	defer C.free(unsafe.Pointer(ct))
	cp := C.CString(relPath)
	defer C.free(unsafe.Pointer(cp))
	cm := C.int(0)
	if commit {
		cm = 1
	}
	rc := C.xd_host_call_close_file(c.ops, ct, cp, C.int(fd), cm, C.int64_t(finalSize))
	if rc != 0 {
		code := enginefacade.ErrStorageCommit
		if !commit {
			code = enginefacade.ErrInternal
		}
		return enginefacade.NewError(code, fmt.Sprintf("host close_file rc=%d", int(rc)))
	}
	return nil
}

func (c *cHostOps) DeleteEntry(targetRef, relPath string) error {
	ct := C.CString(targetRef)
	defer C.free(unsafe.Pointer(ct))
	cp := C.CString(relPath)
	defer C.free(unsafe.Pointer(cp))
	rc := C.xd_host_call_delete_entry(c.ops, ct, cp)
	if rc != 0 {
		return enginefacade.NewError(enginefacade.ErrInternal, fmt.Sprintf("host delete_entry rc=%d", int(rc)))
	}
	return nil
}

func (c *cHostOps) ResolveSecret(ref, key string) (string, error) {
	cr := C.CString(ref)
	defer C.free(unsafe.Pointer(cr))
	ck := C.CString(key)
	defer C.free(unsafe.Pointer(ck))
	buf := make([]byte, enginefacade.HostSecretMaxBytes)
	rc := C.xd_host_call_resolve_secret(c.ops, cr, ck,
		(*C.char)(unsafe.Pointer(&buf[0])), C.size_t(len(buf)))
	if rc == 0 {
		for i, b := range buf {
			if b == 0 {
				return string(buf[:i]), nil
			}
		}
		return "", enginefacade.NewError(enginefacade.ErrLimit, "resolve_secret value is not NUL-terminated within the output buffer")
	}
	switch int(rc) {
	case enginefacade.HostSecretNotFound:
		return "", enginefacade.NewError(enginefacade.ErrNotFound, "resolve_secret: secret not found")
	case enginefacade.HostSecretPermission:
		return "", enginefacade.NewError(enginefacade.ErrStoragePermission, "resolve_secret: permission denied")
	case enginefacade.HostSecretTooLarge:
		return "", enginefacade.NewError(enginefacade.ErrLimit, "resolve_secret: output buffer too small")
	default:
		return "", enginefacade.NewError(enginefacade.ErrInternal, fmt.Sprintf("resolve_secret failed rc=%d", int(rc)))
	}
}

// xd_set_host_ops copies the struct contents (function pointers + userdata)
// into memory owned by the library; the caller may release its own struct
// right after this call.  Passing NULL clears the table.  rc: 0 ok,
// -1 unknown/closed handle or allocation failure.
//
//export xd_set_host_ops
func xd_set_host_ops(h C.uint64_t, ops *C.xd_host_ops) C.int32_t {
	if h == 0 {
		return -1
	}
	if ops == nil {
		return C.int32_t(engineffi.SetHostOps(uint64(h), nil))
	}
	cp := C.xd_host_ops_copy(ops)
	if cp == nil {
		return -1
	}
	// Hold hostOpsMu across SetHostOps so a concurrent xd_destroy cannot free
	// the copy before it is recorded.
	hostOpsMu.Lock()
	rc := engineffi.SetHostOps(uint64(h), &cHostOps{ops: cp})
	if rc != 0 {
		hostOpsMu.Unlock()
		C.xd_host_ops_free(cp)
		return C.int32_t(rc)
	}
	hostOpsByHandle[uint64(h)] = append(hostOpsByHandle[uint64(h)], cp)
	hostOpsMu.Unlock()
	return 0
}

// On rc==0 the caller owns *outJSON (success envelope) or *errJSON (business
// error envelope); on rc<0 *errJSON carries a protocol error envelope.  Every
// non-NULL result must be released with xd_free.
//
//export xd_call
func xd_call(h C.uint64_t, method *C.char, paramsJSON *C.char, outJSON **C.char, errJSON **C.char) C.int32_t {
	if outJSON != nil {
		*outJSON = nil
	}
	if errJSON != nil {
		*errJSON = nil
	}
	m := ""
	if method != nil {
		m = C.GoString(method)
	}
	params := ""
	if paramsJSON != nil {
		params = C.GoString(paramsJSON)
	}
	out, errStr, rc := engineffi.Call(uint64(h), m, params)
	if out != "" && outJSON != nil {
		*outJSON = C.CString(out)
	}
	if errStr != "" && errJSON != nil {
		*errJSON = C.CString(errStr)
	}
	return C.int32_t(rc)
}

// cb is invoked on the engine's single event goroutine with a temporary
// NUL-terminated event JSON string valid only for the duration of the call.
// The callback must not block and must not synchronously call back into the
// engine.  userdata is passed through unchanged.
//
//export xd_subscribe
func xd_subscribe(h C.uint64_t, cb C.xd_event_cb, userdata unsafe.Pointer, outTicket *C.uint64_t) C.int32_t {
	if outTicket != nil {
		*outTicket = 0
	}
	if cb == nil {
		return -2
	}
	ticket, rc := engineffi.Subscribe(uint64(h), func(eventJSON string) {
		cs := C.CString(eventJSON)
		defer C.free(unsafe.Pointer(cs))
		C.xd_invoke_cb(cb, userdata, cs)
	})
	if rc == 0 && outTicket != nil {
		*outTicket = C.uint64_t(ticket)
	}
	return C.int32_t(rc)
}

//export xd_unsubscribe
func xd_unsubscribe(h C.uint64_t, ticket C.uint64_t) C.int32_t {
	return C.int32_t(engineffi.Unsubscribe(uint64(h), uint64(ticket)))
}

//export xd_destroy
func xd_destroy(h C.uint64_t) {
	engineffi.Destroy(uint64(h))
	hostOpsMu.Lock()
	copies := hostOpsByHandle[uint64(h)]
	delete(hostOpsByHandle, uint64(h))
	hostOpsMu.Unlock()
	for _, p := range copies {
		C.xd_host_ops_free(p)
	}
}

//export xd_free
func xd_free(p unsafe.Pointer) {
	if p != nil {
		C.free(p)
	}
}

func main() {}
