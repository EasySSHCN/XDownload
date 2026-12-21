/* xd_engine.h — XDownload mobile engine C ABI v1
 * (W-06 increment 1 subset + W-07 increment 1 host callbacks).
 *
 * Built from cmd/xdengine with -buildmode=c-shared (e.g. libxdengine.so).
 * Only append-only changes are compatible; breaking changes bump
 * xd_abi_version().  Adding xd_set_host_ops() and the xd_host_ops struct is
 * append-only, so xd_abi_version() stays 1.
 * See mobile/docs/p1/w06-increment1.md and w07-increment1.md.
 */
#ifndef XD_ENGINE_H
#define XD_ENGINE_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef uint64_t xd_handle;
typedef void (*xd_event_cb)(void* userdata, const char* event_json);

/* Host callbacks (implemented by the Android EngineHost JNI / Harmony NAPI
 * shim in a later increment).  All callbacks are invoked from engine threads
 * and must be thread-safe; userdata is passed through unchanged.  Callbacks
 * must not synchronously call back into xd_call/xd_set_host_ops/xd_destroy
 * for the same handle.
 *
 * open_write(ud, target_ref, rel_path, size_hint, out_fd, err, errlen)
 *   Open/create target_ref+rel_path.  On success return 0 and store a
 *   descriptor in *out_fd that the ENGINE now owns (host must detach/dup it;
 *   the engine wraps it with os.NewFile and closes it).  size_hint is 0 when
 *   the size is unknown.  On failure return non-zero; if `err` starts with a
 *   contract error code ("E_STORAGE_PERMISSION: denied", ...) that code is
 *   returned to the caller, otherwise E_INTERNAL with the text as detail.
 *
 * close_file(ud, target_ref, rel_path, fd, commit, final_size)
 *   Finalise (commit=1) or abort (commit=0) the entry opened by open_write.
 *   fd is informational only: the engine already closed it, the host must
 *   not read/write/close it here.  commit=1: final_size is the number of
 *   bytes written to the fd.  commit=0: final_size is the staged partial
 *   size.  Return 0 on success; non-zero maps to E_STORAGE_COMMIT
 *   (commit=1) or E_INTERNAL (commit=0).
 *
 * delete_entry(ud, target_ref, rel_path)
 *   Delete the entry (task.action remove with deleteFiles=true).  Return 0
 *   on success, non-zero on failure (E_INTERNAL to the caller).
 *
 * resolve_secret(ud, ref, key, out_value, out_len)
 *   Write a NUL-terminated UTF-8 value into out_value (buffer size out_len,
 *   engine passes 8192 bytes).  key is "headers" (value: JSON object string
 *   {"Header":"value",...}) for headersRef or "proxy" (value: proxy URL)
 *   for proxyRef.  Return 0 on success; 1 = not found (E_NOT_FOUND),
 *   2 = permission denied (E_STORAGE_PERMISSION), 3 = buffer too small
 *   (E_LIMIT), other non-zero = E_INTERNAL.  The engine keeps the value in
 *   memory only and never writes it to its own files. */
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

/* Returns 1 for this contract generation (xd_set_host_ops is append-only). */
uint32_t xd_abi_version(void);

/* config_json: optional JSON object {"dataDir","workDir","logLevel"}.
 * Returns 0 on invalid config or construction failure. */
xd_handle xd_create(const char* config_json);

/* Registers (or clears with NULL) the host callback table for h.  The struct
 * contents are copied by the library, so the caller may release its own
 * struct right after this call.  userdata must stay valid until xd_destroy(h)
 * returns (in-flight callbacks may still use it after xd_set_host_ops(NULL)
 * or a later replacement).  rc: 0 ok, -1 unknown/closed handle or allocation
 * failure. */
int32_t xd_set_host_ops(xd_handle h, const xd_host_ops* ops);

/* Synchronous call.  rc==0: *out_json (ok:true envelope) or *err_json
 * (ok:false business-error envelope) is set; rc<0: protocol error, *err_json
 * carries the error envelope when available.  Free every non-NULL result with
 * xd_free(). */
int32_t xd_call(xd_handle h, const char* method, const char* params_json,
                char** out_json, char** err_json);

/* cb is invoked serially on the engine's single event thread with a temporary
 * event JSON string.  It must not block and must not synchronously call back
 * into the engine.  On success 0 is returned and *out_ticket is set. */
int32_t xd_subscribe(xd_handle h, xd_event_cb cb, void* userdata,
                     uint64_t* out_ticket);
int32_t xd_unsubscribe(xd_handle h, uint64_t ticket);

/* Stops the engine (flush), drains pending events to current subscribers,
 * aborts still-open host entries (close_file commit=0), waits for in-flight
 * host callbacks and releases the handle.  Idempotent. */
void xd_destroy(xd_handle h);
void xd_free(char* p);

#ifdef __cplusplus
}
#endif

#endif /* XD_ENGINE_H */
