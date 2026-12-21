// Package enginefacade is the domain facade consumed by the mobile C ABI
// (internal/engineffi).  It wraps the existing desktop scheduler/persistence
// packages without starting the HTTP RPC server, tray or self-update.
package enginefacade

import "fmt"

// Contract error codes (mirror of mobile/contracts/errors.json, v1 draft).
const (
	ErrState             = "E_STATE"
	ErrNotFound          = "E_NOT_FOUND"
	ErrInvalid           = "E_INVALID"
	ErrStoragePermission = "E_STORAGE_PERMISSION"
	ErrStorageCapability = "E_STORAGE_CAPABILITY"
	ErrStorageCommit     = "E_STORAGE_COMMIT"
	ErrStorageExport     = "E_STORAGE_EXPORT"
	ErrDiskFull          = "E_DISK_FULL"
	ErrNetwork           = "E_NETWORK"
	ErrLimit             = "E_LIMIT"
	ErrCancelled         = "E_CANCELLED"
	ErrUnsupported       = "E_UNSUPPORTED"
	ErrConflict          = "E_CONFLICT"
	ErrInternal          = "E_INTERNAL"
	ErrPayloadTooLarge   = "E_PAYLOAD_TOO_LARGE"
	ErrBadResponse       = "E_BAD_RESPONSE"
	ErrTimeout           = "E_TIMEOUT"
	ErrVersion           = "E_VERSION"
	ErrChecksumMismatch  = "E_CHECKSUM_MISMATCH"
	// ErrProbeFailed is v2-only (LEAD 裁定②): url.probe request/redirect
	// stage failures; detail carries the failure stage, never ref values.
	ErrProbeFailed = "E_PROBE_FAILED"
)

// knownErrorCodes mirrors the 18 frozen contract error codes in errors.json.
var knownErrorCodes = map[string]bool{
	ErrState: true, ErrNotFound: true, ErrInvalid: true,
	ErrStoragePermission: true, ErrStorageCapability: true,
	ErrStorageCommit: true, ErrStorageExport: true,
	ErrDiskFull: true, ErrNetwork: true, ErrLimit: true,
	ErrCancelled: true, ErrUnsupported: true, ErrConflict: true,
	ErrInternal: true, ErrPayloadTooLarge: true, ErrBadResponse: true,
	ErrTimeout: true, ErrVersion: true, ErrChecksumMismatch: true,
	ErrProbeFailed: true,
}

// Error is the wire error object {code, retryable, detail?}.  It implements
// error so it can be returned from helper code, but the facade API returns
// *Error explicitly to keep call sites unambiguous.
type Error struct {
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
	Detail    string `json:"detail,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Detail == "" {
		return e.Code
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Detail)
}

// defaultRetryable mirrors errors.json / errors.v2.json defaults.
func defaultRetryable(code string) bool {
	switch code {
	case ErrNetwork, ErrConflict, ErrInternal, ErrTimeout, ErrStorageCommit, ErrStorageExport:
		return true
	case ErrProbeFailed:
		// v2（LEAD 裁定② 2026-12-20）：url.probe 请求/重定向阶段失败可重试
		// （errors.v2.json E_PROBE_FAILED retryable=true）。S4 contract-runner
		// 真实 adapter 负例实证修复：defaultRetryable 原漏列该码。
		return true
	default:
		return false
	}
}

// NewError builds a contract error object with the default retryable flag.
func NewError(code, detail string) *Error {
	return &Error{Code: code, Retryable: defaultRetryable(code), Detail: detail}
}

func errState(detail string) *Error       { return NewError(ErrState, detail) }
func errNotFound(detail string) *Error    { return NewError(ErrNotFound, detail) }
func errInvalid(detail string) *Error     { return NewError(ErrInvalid, detail) }
func errUnsupported(detail string) *Error { return NewError(ErrUnsupported, detail) }
func errInternal(detail string) *Error    { return NewError(ErrInternal, detail) }
func errConflict(detail string) *Error    { return NewError(ErrConflict, detail) }
func errProbeFailed(detail string) *Error { return NewError(ErrProbeFailed, detail) }
