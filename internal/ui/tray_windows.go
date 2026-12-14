//go:build windows

// Package ui implements the Windows system tray with a hidden message
// window, direct Shell_NotifyIconW calls (no third-party tray library).
package ui

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	className = "XDownloadTrayWnd"
	wmTrayCB  = 0x0400 + 9001 // WM_USER-based private callback
)

// Action ids reported on the Actions channel.
const (
	ActOpenWebUI = "open-webui"
	ActQuit      = "quit"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procRegisterClassEx = user32.NewProc("RegisterClassExW")
	procCreateWindowEx  = user32.NewProc("CreateWindowExW")
	procDefWindowProc   = user32.NewProc("DefWindowProcW")
	procGetMessage      = user32.NewProc("GetMessageW")
	procTranslateMsg    = user32.NewProc("TranslateMessage")
	procDispatchMessage = user32.NewProc("DispatchMessageW")
	procPostQuitMessage = user32.NewProc("PostQuitMessage")
	procDestroyWindow   = user32.NewProc("DestroyWindow")
	procSetForeground   = user32.NewProc("SetForegroundWindow")
	procShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	procCreatePopupMenu = user32.NewProc("CreatePopupMenu")
	procAppendMenu      = user32.NewProc("AppendMenuW")
	procGetCursorPos    = user32.NewProc("GetCursorPos")
	procTrackPopupMenu  = user32.NewProc("TrackPopupMenu")
	procLoadIcon        = user32.NewProc("LoadIconW")
)

var procGetModuleHandle = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type notifyIconData struct {
	CbSize           uint32
	HWnd             windows.HWND
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            windows.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
}

type point struct{ X, Y int32 }

type msg struct {
	Hwnd     windows.HWND
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uintptr
}

// Tray runs the tray icon on a dedicated OS thread. If initialization
// fails (e.g. non-interactive session) the Tray stays inert and Ready()
// reports false — the app keeps running without a tray.
type Tray struct {
	Actions chan string
	ready   chan struct{}

	mu      sync.Mutex
	hwnd    windows.HWND
	loaded  bool
	tooltip string
}

// NewTray spawns the tray thread; never blocks or panics the caller.
func NewTray() *Tray {
	t := &Tray{Actions: make(chan string, 8), ready: make(chan struct{})}
	go func() {
		defer func() { recover() }() // belt & braces: never take the app down
		t.run()
	}()
	return t
}

// Ready reports whether the tray icon is actually registered.
func (t *Tray) Ready() bool {
	select {
	case <-t.ready:
		return true
	default:
		return false
	}
}

// Logger, when set, receives tray lifecycle traces (wired from main).
var Logger func(format string, a ...any)

func trayLog(format string, a ...any) {
	if Logger != nil {
		Logger("tray: "+format, a...)
	}
}

func (t *Tray) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cls, _ := windows.UTF16PtrFromString(className)
	var wc wndClassEx
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.LpfnWndProc = syscall.NewCallback(t.wndProc)
	hInstPtr, _, _ := procGetModuleHandle.Call(0)
	hInst := windows.Handle(hInstPtr)
	wc.HInstance = hInst
	wc.LpszClassName = cls
	atom, _, regErr := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		trayLog("register class failed: %v", regErr)
		return
	}
	// HWND_MESSAGE = (HWND)-3 → message-only window
	const hwndMessage = ^uintptr(2)
	hwndPtr, _, createErr := procCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)),
		0, 0, 0, 0, 0,
		hwndMessage,
		0, uintptr(hInst), 0)
	if hwndPtr == 0 {
		trayLog("create window failed: %v", createErr)
		return
	}
	trayLog("message window created")
	t.mu.Lock()
	t.hwnd = windows.HWND(hwndPtr)
	t.tooltip = "XDownload — 多协议下载器"
	t.mu.Unlock()

	if !t.addIcon() {
		trayLog("icon registration failed (Shell_NotifyIcon NIM_ADD)")
		return
	}
	trayLog("icon registered, entering message loop")
	t.mu.Lock()
	t.loaded = true
	t.mu.Unlock()
	close(t.ready)

	var m msg
	for {
		ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if ret == 0 { // WM_QUIT
			break
		}
		procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (t *Tray) data() notifyIconData {
	t.mu.Lock()
	hwnd, tip := t.hwnd, t.tooltip
	t.mu.Unlock()
	ni := notifyIconData{}
	ni.CbSize = uint32(unsafe.Sizeof(ni))
	ni.HWnd = hwnd
	ni.UID = 1
	ni.UFlags = 0x1 | 0x2 | 0x4 // NIF_MESSAGE | NIF_ICON | NIF_TIP
	ni.UCallbackMessage = wmTrayCB
	ico, _, _ := procLoadIcon.Call(0, 32512) // IDI_APPLICATION fallback
	ni.HIcon = windows.Handle(ico)
	tipPtr, _ := windows.UTF16PtrFromString(tip)
	copy(ni.SzTip[:], tipToU16(tipPtr))
	return ni
}

func tipToU16(p *uint16) []uint16 {
	if p == nil {
		return nil
	}
	s := unsafe.Slice(p, 127)
	out := make([]uint16, 0, 128)
	for _, c := range s {
		if c == 0 {
			break
		}
		out = append(out, c)
	}
	return out
}

func (t *Tray) addIcon() bool {
	ni := t.data()
	r, _, _ := procShellNotifyIcon.Call(0 /*NIM_ADD*/, uintptr(unsafe.Pointer(&ni)))
	return r != 0
}

func (t *Tray) wndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmTrayCB:
		switch lParam & 0xFFFF {
		case 0x0201, 0x0203: // left down / double click
			t.post("open-webui")
		case 0x0204, 0x0205: // right down / up
			t.showMenu(hwnd)
		}
		return 0
	case 0x0010: // WM_CLOSE
		procDestroyWindow.Call(uintptr(hwnd))
		return 0
	}
	ret, _, _ := procDefWindowProc.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func (t *Tray) showMenu(hwnd windows.HWND) {
	menu, _, _ := procCreatePopupMenu.Call()
	appendItem(menu, 1001, "打开 WebUI")
	appendItem(menu, 1002, "退出 XDownload")
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForeground.Call(uintptr(hwnd)) // menu dismisses correctly
	const tpmRightAlign, tpmRetCmd = 0x0008, 0x0100
	sel, _, _ := procTrackPopupMenu.Call(menu, tpmRightAlign|tpmRetCmd,
		uintptr(pt.X), uintptr(pt.Y), 0, uintptr(hwnd), 0)
	switch sel {
	case 1001:
		t.post("open-webui")
	case 1002:
		t.post("quit")
		procPostQuitMessage.Call(0)
	}
}

func appendItem(menu uintptr, id uintptr, label string) {
	p, _ := windows.UTF16PtrFromString(label)
	procAppendMenu.Call(menu, 0x0 /*MF_STRING*/, id, uintptr(unsafe.Pointer(p)))
}

func (t *Tray) post(a string) {
	select {
	case t.Actions <- a:
	default:
	}
}

// UpdateTip refreshes the tray tooltip; no-op before ready.
func (t *Tray) UpdateTip(tip string) {
	if !t.Ready() {
		return
	}
	t.mu.Lock()
	t.tooltip = tip
	hwnd := t.hwnd
	t.mu.Unlock()
	ni := t.data()
	ni.HWnd = hwnd
	ni.UFlags = 0x1 | 0x4 // NIF_MESSAGE | NIF_TIP
	ni.UCallbackMessage = wmTrayCB
	procShellNotifyIcon.Call(1 /*NIM_MODIFY*/, uintptr(unsafe.Pointer(&ni)))
}

// Quit removes the icon and stops the tray loop.
func (t *Tray) Quit() {
	if !t.Ready() {
		return
	}
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	ni := t.data()
	ni.HWnd = hwnd
	procShellNotifyIcon.Call(2 /*NIM_DELETE*/, uintptr(unsafe.Pointer(&ni)))
	procPostMessage := user32.NewProc("PostMessageW")
	procPostMessage.Call(uintptr(hwnd), 0x0010, 0, 0) // WM_CLOSE → loop ends
}
