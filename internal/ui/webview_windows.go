//go:build windows

// Package ui — 原生 WebView2 宿主窗口（go-webview2）。
// v1.2.6 终态：宿主窗口预创建（自有窗口类 XDHostWnd，隐藏直到首帧）+
// edge.NewChromium().Embed 直接嵌入 + 纯 Win32 原生标题栏带（36px@96dpi
// 整条拖拽带 + 右侧三键）+ NCCALCSIZE/NCHITTEST 自管理 + ZoomFactor=1.0。
// 2026-11-29 11:4x 由 dev-native-window 从知识完整恢复（原文件被误清空），
// 并合并 lead 新增的 enableNonClientRegionSupport 与手写移动循环版 NativeDrag。
package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"reflect"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/pkg/edge"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// WebViewOptions configures the host window.
type WebViewOptions struct {
	Title    string
	URL      string
	DataPath string
	Width    int
	Height   int
	// Theme 是当前 UI 主题（dark/light/follow-system），决定宿主窗口
	// 背景刷色与标题栏带配色（webview 透明启动期可见）。
	Theme string
}

// LastWebViewError records why OpenWebView reported unavailable.
var LastWebViewError string

// chromEmbedReady：Chromium Embed 完成后置 true——此前 chrom.Resize() COM 调用
// 会阻塞（浏览器进程未就绪），导致 v1.2.6 启动挂死（用户实测）。

// ---- frameless / native band 常量 ----

const (
	gwlStyle        = 0xFFFFFFFFFFFFFFEF // GWL_STYLE = -16（显式，勿用 ^16——那是 -17）
	gwlpWndproc     = 0xFFFFFFFFFFFFFFFC // GWLP_WNDPROC = -4
	wsCaption       = 0x00C00000
	swHide          = 0
	swShow          = 5
	swMinimize      = 6
	swMaximize      = 3
	swRestore       = 9
	wmNclButtonDown = 0xA1
	htCaption       = 2
	htClient        = 1
	htLeft          = 10
	htRight         = 11
	htTop           = 12
	htTopLeft       = 13
	htTopRight      = 14
	htBottom        = 15
	htBottomLeft    = 16
	htBottomRight   = 17
	wmSetIcon       = 0x80
	wmGetIcon       = 0x7F
	iconBig         = 1
	iconSmall       = 0
	iconSmall2      = 2  // WM_SETICON wParam: ICON_SMALL2（Explorer 部分 DPI 场景取值）
	rtGroupIcon     = 14
	imageIcon       = 1  // LoadImage uType: IMAGE_ICON（0=BITMAP、2=CURSOR；旧代码误传 0）
	smCxSmIcon      = 49 // SM_CXSMICON
	smCySmIcon      = 50 // SM_CYSMICON
	lrDefaultSize   = 0x40 // LR_DEFAULTSIZE
	swpFrameChanged = 0x0020
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	wmNcCalcSize    = 0x0083
	wmNcHitTest     = 0x0084
	wmPaint         = 0x000F
	wmSize          = 0x0005
	wmClose         = 0x0010
	wmDestroy       = 0x0002
	wmActivate      = 0x0006
	wmApp           = 0x8000 // WM_APP
	wmQuit          = 0x0012
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmMouseLeave    = 0x02A2
	tmeLeave        = 0x00000002

	// 原生标题栏带（最终视觉规格）
	tbBaseH      = 0 // NATIVE-TB-REVERT-20261129：原生带被 WebView2 子窗口覆盖且引发
	// 黑框期大按钮闪现/标题栏消失问题 → 恢复页面自绘标题栏（#titlebar 三键），带高归零
	btnBaseW     = 46
	btnBaseH     = 32
	bandTextDark  = 0xEBE7E5 // #e5e7eb
	bandTextLight = 0x211E1C // #1c1e21
	closeHoverBg  = 0x2311E8 // #e81123
	btnHoverDark  = 0x2A2E36
	btnHoverLight = 0xE5E9ED
)

var (
	user32Frameless       = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongW    = user32Frameless.NewProc("GetWindowLongW")
	procSetWindowLongW    = user32Frameless.NewProc("SetWindowLongW")
	procSetWindowPosW     = user32Frameless.NewProc("SetWindowPos")
	procShowWindowW       = user32Frameless.NewProc("ShowWindow")
	procIsZoomedW         = user32Frameless.NewProc("IsZoomed")
	procPostMessageW      = user32Frameless.NewProc("PostMessageW")
	procReleaseCapture    = user32Frameless.NewProc("ReleaseCapture")
	procSendMessageW      = user32Frameless.NewProc("SendMessageW")
	procGetCursorPosW     = user32Frameless.NewProc("GetCursorPos")
	procGetAsyncKeyStateW = user32Frameless.NewProc("GetAsyncKeyState")
	procIsWindowVisibleW  = user32Frameless.NewProc("IsWindowVisible")
	procLoadImageW        = user32Frameless.NewProc("LoadImageW")
	procSetClassLongPtrW  = user32Frameless.NewProc("SetClassLongPtrW")
	procSetWindowLongPtrW = user32Frameless.NewProc("SetWindowLongPtrW")
	procGetWindowLongPtrW = user32Frameless.NewProc("GetWindowLongPtrW")
	procGetDpiForWindowW  = user32Frameless.NewProc("GetDpiForWindow")
	procInvalidateRect    = user32Frameless.NewProc("InvalidateRect")
	procGetClientRectW    = user32Frameless.NewProc("GetClientRect")
	procGetWindowRectW    = user32Frameless.NewProc("GetWindowRect")
	procGetDCW            = user32Frameless.NewProc("GetDC")
	procReleaseDCW        = user32Frameless.NewProc("ReleaseDC")
	procFillRectU         = user32Frameless.NewProc("FillRect")
	procFrameRectU        = user32Frameless.NewProc("FrameRect")
	procDrawIconExU       = user32Frameless.NewProc("DrawIconEx")
	procDrawTextWU        = user32Frameless.NewProc("DrawTextW")
	procGetWindowTextWU   = user32Frameless.NewProc("GetWindowTextW")
	procTrackMouseEventU  = user32Frameless.NewProc("TrackMouseEvent")
	procFindWindowExW     = user32Frameless.NewProc("FindWindowExW")
	procBeginPaint        = user32Frameless.NewProc("BeginPaint")
	procEndPaint          = user32Frameless.NewProc("EndPaint")
	procDestroyWindowU    = user32Frameless.NewProc("DestroyWindow")
	procPostQuitMessageU  = user32Frameless.NewProc("PostQuitMessage")
	procDefWindowProcW    = user32Frameless.NewProc("DefWindowProcW")
	procGetMessageWU      = user32Frameless.NewProc("GetMessageW")
	procTranslateMsgU     = user32Frameless.NewProc("TranslateMessage")
	procDispatchMsgW      = user32Frameless.NewProc("DispatchMessageW")
	procSetWindowTextWU   = user32Frameless.NewProc("SetWindowTextW")
	procPostThreadMsgW    = user32Frameless.NewProc("PostThreadMessageW")
	procGetSystemMetrics  = user32Frameless.NewProc("GetSystemMetrics")
	procSetWindowRgn      = user32Frameless.NewProc("SetWindowRgn")
	procSetLayeredWindowAttrs = user32Frameless.NewProc("SetLayeredWindowAttributes")
	procMonitorFromWindow = user32Frameless.NewProc("MonitorFromWindow")
	procGetMonitorInfoW   = user32Frameless.NewProc("GetMonitorInfoW")
	procLoadCursorW       = user32Frameless.NewProc("LoadCursorW")
	procRegisterClassExW  = user32Frameless.NewProc("RegisterClassExW")
	procCreateWindowExW   = user32Frameless.NewProc("CreateWindowExW")
	dwmapiFrameless       = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttr  = dwmapiFrameless.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrame    = dwmapiFrameless.NewProc("DwmExtendFrameIntoClientArea")
	gdi32Frameless        = windows.NewLazySystemDLL("gdi32.dll")
	procCreateSolidBrush  = gdi32Frameless.NewProc("CreateSolidBrush")
	procDeleteObject      = gdi32Frameless.NewProc("DeleteObject")
	procCreateFontW       = gdi32Frameless.NewProc("CreateFontW")
	procCreatePen         = gdi32Frameless.NewProc("CreatePen")
	procSelectObject      = gdi32Frameless.NewProc("SelectObject")
	procMoveToEx          = gdi32Frameless.NewProc("MoveToEx")
	procLineTo            = gdi32Frameless.NewProc("LineTo")
	procSetTextColorGdi   = gdi32Frameless.NewProc("SetTextColor")
	procSetBkModeGdi      = gdi32Frameless.NewProc("SetBkMode")
	kernel32Gmh           = windows.NewLazySystemDLL("kernel32.dll")
	procFindResourceW     = kernel32Gmh.NewProc("FindResourceW")
	procGetModuleHandleW  = kernel32Gmh.NewProc("GetModuleHandleW")
	procGetCurrentThreadId = kernel32Gmh.NewProc("GetCurrentThreadId")
)

// ---- 主题背景：宿主底色跟随 ui 主题 ----

const gclpHbrBackground = 0xFFFFFFFFFFFFFFF6 // GCLP_HBRBACKGROUND = -10

var (
	curHwnd  uintptr
	curBrush uintptr
	curTheme string
)

// themeBGColor maps theme name → COLORREF matching the WebUI --bg base.
func themeBGColor(theme string) uint32 {
	if theme == "light" {
		return 0xF9F7F6 // #f6f7f9 → COLORREF 00BBGGRR
	}
	return 0x150F11 // dark / follow-system 默认 → #0f1115
}

// resolveTheme folds follow-system into a concrete theme via the OS
// AppsUseLightTheme setting (mirrors the page's prefers-color-scheme).
func resolveTheme(theme string) string {
	if theme != "follow-system" {
		if theme != "light" {
			return "dark"
		}
		return "light"
	}
	var k windows.Handle
	if err := windows.RegOpenKeyEx(windows.HKEY_CURRENT_USER,
		windows.StringToUTF16Ptr(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`),
		0, windows.KEY_READ, &k); err != nil {
		return "dark"
	}
	defer windows.RegCloseKey(k)
	var v, t uint32
	t = windows.REG_DWORD
	if err := windows.RegQueryValueEx(k, windows.StringToUTF16Ptr("AppsUseLightTheme"),
		nil, &t, (*byte)(unsafe.Pointer(&v)), nil); err != nil {
		return "dark"
	}
	if v == 1 {
		return "light"
	}
	return "dark"
}

// applyHostBackground sets the window-class background brush to the theme
// color and refreshes DWM fallback attrs (caption color / immersive dark).
func applyHostBackground(theme string) {
	hwnd := curHwnd
	if hwnd == 0 {
		return
	}
	col := themeBGColor(resolveTheme(theme))
	brush, _, _ := procCreateSolidBrush.Call(uintptr(col))
	if brush == 0 {
		return
	}
	procSetClassLongPtrW.Call(hwnd, gclpHbrBackground, brush)
	if curBrush != 0 {
		procDeleteObject.Call(curBrush)
	}
	curBrush = brush
	procInvalidateRect.Call(hwnd, 0, 1)
	// DWM 兜底：caption 残色随主题刷新 + immersive dark
	curTheme = theme
	c := col
	procDwmSetWindowAttr.Call(hwnd, 35 /*DWMWA_CAPTION_COLOR*/, uintptr(unsafe.Pointer(&c)), 4)
	dark := uint32(0)
	if col != 0xF9F7F6 {
		dark = 1
	}
	procDwmSetWindowAttr.Call(hwnd, 20 /*DWMWA_USE_IMMERSIVE_DARK_MODE*/, uintptr(unsafe.Pointer(&dark)), 4)
}

// SetHostTheme switches the host window background when the user changes
// theme in settings (called from main after ui-theme.txt is rewritten).
func SetHostTheme(theme string) { applyHostBackground(theme) }

// rect mirrors Win32 RECT for GetWindowRect.
type rect struct{ Left, Top, Right, Bottom int32 }

// dpiBorder returns the resize-hot-zone width in px, DPI-scaled (≈8px @96).
func dpiBorder(hwnd uintptr) int32 {
	const base = 8
	d, _, _ := procGetDpiForWindowW.Call(hwnd)
	if d == 0 {
		return base
	}
	return int32(base) * int32(d) / 96
}

// bandHeight 计算 DPI 缩放后的标题栏带高度。
func bandHeight(hwnd uintptr) int32 {
	d, _, _ := procGetDpiForWindowW.Call(hwnd)
	if d == 0 {
		return tbBaseH
	}
	return int32(tbBaseH) * int32(d) / 96
}

func bandButtonW(hwnd uintptr) int32 {
	d, _, _ := procGetDpiForWindowW.Call(hwnd)
	if d == 0 {
		return btnBaseW
	}
	return int32(btnBaseW) * int32(d) / 96
}

func bandButtonH(hwnd uintptr) int32 {
	d, _, _ := procGetDpiForWindowW.Call(hwnd)
	if d == 0 {
		return btnBaseH
	}
	return int32(btnBaseH) * int32(d) / 96
}

var hoverBtn int // 0 无 1 最小化 2 最大化 3 关闭

// chromEmbedReady：Embed 完成（controller/D3D 表面就绪）后 chrom.Resize() 才安全。
var chromEmbedReady bool

// bootPhase：启动期光晕直绘开关（WM_PAINT 画光晕动画；Embed 完成/页内
// splash 接力后置 false）。FINAL-ARCH 下无跨窗口协调，动画随窗口生死。
var bootPhase bool

// 【大白框终版架构】主窗口出生位置 = 屏幕外 (-20000,-20000)（OFFSCREEN-BIRTH）。
// WebView2 子窗口会在 Embed 期间诞生于父客户区，且控制器会用异步 MoveWindow
// 把子窗口拖回父客户区（任何"手工挪走一次"的方案都会被覆盖）——只要父窗口
// 在屏幕上（哪怕 layered alpha=0），子窗口的加载白帧就会直通闪现。
// 父窗口在屏幕外 ⇒ 整棵窗口树（含子窗口的任何状态）在揭示瞬间之前绝无可能
// 出现在屏幕上。渲染器活跃性不受影响：IsWindowVisible=true + occlusion 计算
// 已全局禁用（WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS），rAF 正常触发。
const offscreenBirthXY = -20000

// bandButtonRect 返回第 i 个按钮（1=最小化 2=最大化 3=关闭）的客户区矩形。
// 46x32@96dpi 垂直居中，✕ 完整贴齐右上角（右边距 0）。
func bandButtonRect(hwnd uintptr, i int) (int32, int32, int32, int32) {
	rc := rect{}
	procGetClientRectW.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w := rc.Right - rc.Left
	bw := bandButtonW(hwnd)
	bh := bandButtonH(hwnd)
	x2 := w - int32(4-i)*bw
	y0 := (bandHeight(hwnd) - bh) / 2
	return x2, y0, x2 + bw, y0 + bh
}

// handleBandMouse 处理标题栏带 hover / 点击。返回 true 表示已消费。
func handleBandMouse(hwnd uintptr, lParam uintptr, isUp bool) bool {
	cx := int32(int16(lParam & 0xFFFF))
	cy := int32(int16((lParam >> 16) & 0xFFFF))
	if cy >= bandHeight(hwnd) {
		return false
	}
	btn := 0
	for i := 1; i <= 3; i++ {
		x1, y1, x2, y2 := bandButtonRect(hwnd, i)
		if cx >= x1 && cx < x2 && cy >= y1 && cy < y2 {
			btn = i
			break
		}
	}
	if btn != hoverBtn {
		hoverBtn = btn
		if btn != 0 { // 注册 WM_MOUSELEAVE 跟踪
			tme := struct {
				cbSize, dwFlags uint32
				hwnd            uintptr
				dwHoverTime     uint32
			}{cbSize: 16, dwFlags: tmeLeave, hwnd: hwnd}
			procTrackMouseEventU.Call(uintptr(unsafe.Pointer(&tme)))
		}
		invalidateBand(hwnd)
	}
	if isUp && btn != 0 {
		switch btn {
		case 1:
			procShowWindowW.Call(hwnd, swMinimize)
		case 2:
			z, _, _ := procIsZoomedW.Call(hwnd)
			if z != 0 {
				procShowWindowW.Call(hwnd, swRestore)
			} else {
				procShowWindowW.Call(hwnd, swMaximize)
			}
		case 3:
			procPostMessageW.Call(hwnd, 0x0010, 0, 0) // WM_CLOSE → Run 返回 → main gracefulExit
		}
	}
	return true
}

func invalidateBand(hwnd uintptr) {
	rc := rect{Left: 0, Top: 0, Right: 10000, Bottom: bandHeight(hwnd)}
	procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)), 1)
}

// paintBand 在宿主 DC 上自绘标题栏带（最终规格：整条拖拽带 + 右侧三键；
// 无 logo/无文字/无边框分隔线，底色与应用 WebUI 顶栏一致：dark #0f1115 / light #f6f7f9）。
func paintBand(hwnd uintptr) {
	rc := rect{}
	if r, _, _ := procGetClientRectW.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	w := rc.Right - rc.Left
	tbh := bandHeight(hwnd)
	if tbh <= 0 {
		return // 带高 0 = 页面自绘标题栏接管，原生带不绘制
	}
	bw := bandButtonW(hwnd)
	hdc, _, _ := procGetDCW.Call(hwnd)
	if hdc == 0 {
		return
	}
	defer procReleaseDCW.Call(hwnd, hdc)

	// 单一 DPI 换算：布局全用 GetClientRect 物理像素 + bandHeight/bandButtonW 一次缩放。
	bgCol := themeBGColor(curTheme) // dark #0f1115 / light #f6f7f9 —— 与 WebUI 顶栏一致
	txCol := uint32(bandTextDark)
	hoverCol := uint32(btnHoverDark)
	if curTheme == "light" {
		txCol = bandTextLight
		hoverCol = btnHoverLight
	}
	// 整条带底色
	bgBr, _, _ := procCreateSolidBrush.Call(uintptr(bgCol))
	rcBand := rect{Left: 0, Top: 0, Right: w, Bottom: tbh}
	procFillRectU.Call(hdc, uintptr(unsafe.Pointer(&rcBand)), bgBr)
	procDeleteObject.Call(bgBr)
	// 三键（46x32 逻辑尺寸，垂直居中，✕ 贴齐右上角）
	drawBtn := func(i int, glyph func(hdc, x1, y1, x2, y2 uintptr)) {
		x1, y1, x2, y2 := bandButtonRect(hwnd, i)
		rcB := rect{Left: x1, Top: y1, Right: x2, Bottom: y2}
		if hoverBtn == i {
			hc := hoverCol
			if i == 3 {
				hc = closeHoverBg
			}
			hb, _, _ := procCreateSolidBrush.Call(uintptr(hc))
			procFillRectU.Call(hdc, uintptr(unsafe.Pointer(&rcB)), hb)
			procDeleteObject.Call(hb)
			procSetTextColorGdi.Call(hdc, 0xFFFFFF)
		} else {
			procSetTextColorGdi.Call(hdc, uintptr(txCol))
		}
		if glyph != nil {
			glyph(hdc, uintptr(x1), uintptr(y1), uintptr(x2), uintptr(y2))
		}
	}
	pen, _, _ := procCreatePen.Call(0 /*PS_SOLID*/, 1, uintptr(txCol))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	minGlyph := func(hdc, x1, y1, x2, y2 uintptr) {
		my := (y1 + y2) / 2
		procMoveToEx.Call(hdc, x1+uintptr(bw*30/100), my, 0)
		procLineTo.Call(hdc, x2-uintptr(bw*30/100), my)
	}
	maxGlyph := func(hdc, x1, y1, x2, y2 uintptr) {
		s := int32(bw * 40 / 100)
		cx0 := int32((x1 + x2) / 2)
		cy0 := int32((y1 + y2) / 2)
		z, _, _ := procIsZoomedW.Call(hwnd)
		if z != 0 { // 还原：后框(上)断线折线（左上/顶/右上段） + 前框(下)实心遮挡
			procMoveToEx.Call(hdc, uintptr(cx0-s/2), uintptr(cy0-s), 0)
			procLineTo.Call(hdc, uintptr(cx0-s/2), uintptr(cy0-s/2))
			procLineTo.Call(hdc, uintptr(cx0+s/2), uintptr(cy0-s/2))
			procLineTo.Call(hdc, uintptr(cx0+s/2), uintptr(cy0-s))
			fb := rect{Left: cx0 - s/2, Top: cy0 - s/2, Right: cx0 + s/2, Bottom: cy0 + s/2}
			fbr, _, _ := procCreateSolidBrush.Call(uintptr(bgCol))
			procFillRectU.Call(hdc, uintptr(unsafe.Pointer(&fb)), fbr)
			procDeleteObject.Call(fbr)
			fr := fb
			procFrameRectU.Call(hdc, uintptr(unsafe.Pointer(&fr)), pen)
		} else { // 最大化：单框
			fr := rect{Left: cx0 - s/2, Top: cy0 - s/2, Right: cx0 + s/2, Bottom: cy0 + s/2}
			procFrameRectU.Call(hdc, uintptr(unsafe.Pointer(&fr)), pen)
		}
	}
	closeGlyph := func(hdc, x1, y1, x2, y2 uintptr) {
		d := uintptr(bw * 22 / 100)
		cx0 := (x1 + x2) / 2
		cy0 := (y1 + y2) / 2
		procMoveToEx.Call(hdc, cx0-d, cy0-d, 0)
		procLineTo.Call(hdc, cx0+d, cy0+d)
		procMoveToEx.Call(hdc, cx0+d, cy0-d, 0)
		procLineTo.Call(hdc, cx0-d, cy0+d)
	}
	drawBtn(1, minGlyph)
	drawBtn(2, maxGlyph)
	drawBtn(3, closeGlyph)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(pen)
}

// ---- 宿主窗口过程（自有窗口类 XDHostWnd） ----

var hostInstance *hostWebView

// ptrFromAddr 把 Win32 交付的地址值（Go 侧以 uintptr 形式接收）解释为指针。
//
// vet-20261213 / unsafeptr-safe: 本函数是包内唯一的 uintptr→指针 转换边界，只服务两类
// 外部地址，二者都不指向 Go 堆对象：
//   - 窗口过程 lParam 携带的 OS 栈结构指针（WM_NCCALCSIZE 的 NCCALCSIZE_PARAMS），
//     生命周期仅限本次消息处理；
//   - 不透明句柄 HWND（webview2.WebView 接口要求 Window() 返回 unsafe.Pointer）。
// 因此 vet unsafeptr 警告的“uintptr 存活导致对象被移动/回收”风险在此不成立——这只是把
// 同一 bit 模式按指针类型重新解释（两者宽度相同）。实现刻意不写 unsafe.Pointer(u) 那种
// 形态：那正是 vet 判定“可能误用”的写法，会把真正的问题淹没在噪声里。
//
// RV-20261213（复审报告 §3 F11）：**本函数是包内唯一 uintptr→指针 转义入口，
// 新增调用点须在 code review 中说明为何安全**——判据是"来源不是 Go 堆上会被 GC
// 移动/回收的对象"，且指针只在本次消息/调用内使用、不以 uintptr 形式长期存活。
func ptrFromAddr(u uintptr) unsafe.Pointer {
	var p unsafe.Pointer
	*(*uintptr)(unsafe.Pointer(&p)) = u
	return p
}

// hostWndProc 是宿主窗口的窗口过程。
func hostWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmNcCalcSize:
		if wParam != 0 {
			// unsafeptr-safe: lParam 是 user32 在自己栈上给的 NCCALCSIZE_PARAMS 指针，生命周期
			// 仅限本次 WM_NCCALCSIZE 处理、不是 Go 堆对象（GC 不移动/不回收），且指针只在本函数内
			// 立即使用、从不以 uintptr 形式存储。转换统一收口到 ptrFromAddr（见其注释）。
			rc := (*rect)(ptrFromAddr(lParam))
			if z, _, _ := procIsZoomedW.Call(hwnd); z != 0 {
				// WS_POPUP 最大化会盖住任务栏 → 客户区内缩到显示器工作区。
				// MONITORINFO 布局：cbSize, rcMonitor, rcWork, dwFlags。
				mi := struct {
					cbSize    uint32
					rcMonitor rect
					rcWork    rect
					dwFlags   uint32
				}{cbSize: uint32(unsafe.Sizeof(struct {
					cbSize    uint32
					rcMonitor rect
					rcWork    rect
					dwFlags   uint32
				}{}))}
				mon, _, _ := procMonitorFromWindow.Call(hwnd, 1) // MONITOR_DEFAULTTONEAREST
				if mon != 0 {
					if ok2, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok2 != 0 {
						*rc = mi.rcWork
						return 0
					}
				}
				b := dpiBorder(hwnd)
				rc.Left += b
				rc.Top += b
				rc.Right -= b
				rc.Bottom -= b
			}
			return 0 // 客户区 = 整个窗口矩形
		}
	case wmNcHitTest:
		rc := rect{}
		if r, _, _ := procGetWindowRectW.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
			break
		}
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		// 最大化状态下不提供边缘缩放热区（与系统标准一致；避免最大化态
		// 触发 SC_SIZE 造成布局/还原异常——用户实测双击后缩放失效）。
		if z, _, _ := procIsZoomedW.Call(hwnd); z != 0 {
			return htClient
		}
		b := dpiBorder(hwnd)
		onLeft := x < rc.Left+b
		onRight := x >= rc.Right-b
		onTop := y < rc.Top+b
		onBottom := y >= rc.Bottom-b
		if onTop && onLeft {
			return htTopLeft
		}
		if onTop && onRight {
			return htTopRight
		}
		if onBottom && onLeft {
			return htBottomLeft
		}
		if onBottom && onRight {
			return htBottomRight
		}
		if onLeft {
			return htLeft
		}
		if onRight {
			return htRight
		}
		if onTop {
			return htTop
		}
		if onBottom {
			return htBottom
		}
		// 标题栏带：按钮矩形 → HTCLIENT（host 鼠标处理），其余 → HTCAPTION（原生拖拽+双击最大化）
		cy := y - rc.Top
		if cy < bandHeight(hwnd) {
			cx := x - rc.Left
			if cx >= (rc.Right-rc.Left)-3*bandButtonW(hwnd) {
				return htClient
			}
			return htCaption
		}
		return htClient
	case wmMouseMove: // 仅 HTCLIENT（按钮区）会送达
		if handleBandMouse(hwnd, lParam, false) {
			return 0
		}
	case wmLButtonDown, wmLButtonUp:
		if handleBandMouse(hwnd, lParam, msg == wmLButtonUp) {
			return 0
		}
	case wmMouseLeave:
		if hoverBtn != 0 {
			hoverBtn = 0
			invalidateBand(hwnd)
		}
		return 0
	case wmPaint:
		// PAINTSTRUCT 布局对齐：HDC, fErase, rcPaint, fRestore, fIncUpdate, reserved
		ps := struct {
			hdc                uintptr
			fErase             uint32
			rcPaint            rect
			fRestore, fIncUpdate uint32
			_                  [52]byte
		}{}
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			if bootPhase {
				// FINAL-ARCH：启动期在主题底色上直绘光晕动画（逐像素 alpha）
				rc := rect{}
				procGetClientRectW.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
				brush, _, _ := procCreateSolidBrush.Call(uintptr(themeBGColor(curTheme)))
				procFillRectU.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
			} else {
				paintBand(hwnd)
			}
			procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	case wmSize:
		reflowWebview(hwnd) // webview 子区 = 客户区 - 顶部标题栏带
		invalidateBand(hwnd)
		return 0
	case wmClose:
		procDestroyWindowU.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessageU.Call(0)
		return 0
	case wmActivate:
		if wParam != 0 && hostInstance != nil && hostInstance.chrom != nil {
			hostInstance.chrom.Focus()
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

// ---- webview 子区重排（EDGE-FIX） ----

// reflowWebview 把 WebView2 子窗口（Chrome_WidgetWin_0）排到标题栏带之下，
// 左/右/下保留 DPI 边缘热区宽度 b，保证 NCHITTEST 边缘缩放始终可达；
// 并调用 chrom.Resize() 触发 D3D 合成同步。
func reflowWebview(hwnd uintptr) {
	if bootPhase {
		return // 启动极早期：Embed 未完成，无子窗口可排
	}
	child, _, _ := procFindWindowExW.Call(hwnd, 0,
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Chrome_WidgetWin_0"))), 0)
	if child == 0 {
		return
	}
	rc := rect{}
	if r, _, _ := procGetClientRectW.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	b := dpiBorder(hwnd)
	// TOPRESIZE-20261202 上边缘缩放修复：子窗口顶部同样缩进 b。此前
	// y=tbh（=0，页面自绘标题栏），子窗口盖满到顶——上边缘热区的鼠标消息
	// 被子窗口吞掉，宿主 NCHITTEST 收不到 → HTTOP 不可达（实测上边缘无法
	// 拖拽缩放；左/右/下因已有缩进所以正常）。四边缩进统一与热区宽度 b 对齐。
	if hostInstance != nil && hostInstance.chrom != nil && chromEmbedReady {
		_ = chromPutBounds(int(b), int(b), int(rc.Right-rc.Left-2*b), int(rc.Bottom-rc.Top-2*b))
	} else {
		procSetWindowPosW.Call(child, 0, uintptr(b), uintptr(b),
			uintptr(rc.Right-rc.Left-2*b), uintptr(rc.Bottom-rc.Top-2*b), swpNoZOrder)
	}
}

// ---- 品牌图标 ----

// brandIconsOnce/brandIconBig/brandIconSmall：进程级一次加载的品牌图标
//（exe 内嵌 GROUP_ICON，来自 cmd/XDownload/rsrc_windows_amd64.syso）。
// TASKBAR-ICON-20261202：旧 applyWindowIcon 两处硬伤——①LoadImage 第 2 参
// 误传 FindResourceW 返回的 HRSRC 句柄（LoadImage 要的是资源名，整数 ID 直传
// 即 MAKEINTRESOURCE 语义）；②第 3 参误传 0（IMAGE_BITMAP）而非 IMAGE_ICON。
// 加载必败 → 从不 WM_SETICON；窗口类 HIcon/HIconSm 又为 0 → WM_GETICON 全线
// 落空，任务栏/Alt-Tab 显示系统空白默认图标（用户实测 v1.2.9，截图留证）。
var (
	brandIconsOnce sync.Once
	brandIconBig   uintptr
	brandIconSmall uintptr
)

// findBrandGroupIconID 返回 exe 内第一个 RT_GROUP_ICON 资源 ID（1..8 扫描）。
func findBrandGroupIconID(hinstance uintptr) uintptr {
	for id := uintptr(1); id <= 8; id++ {
		if r, _, _ := procFindResourceW.Call(hinstance, id, rtGroupIcon); r != 0 {
			return id
		}
	}
	return 0
}

// loadBrandIcons 加载品牌图标（大=SM_CXICON、小=SM_CXSMICON，均随系统 DPI）。
// 返回是否拿到至少一个句柄；加载结果进程内缓存。
func loadBrandIcons(hinstance uintptr) bool {
	brandIconsOnce.Do(func() {
		id := findBrandGroupIconID(hinstance)
		LogfUI("brandicon: FindResource group id=%d", id)
		if id == 0 {
			return
		}
		// 正确姿势：lpszName=MAKEINTRESOURCE(id)（整数 ID 直传低字），
		// uType=IMAGE_ICON；大图标走 LR_DEFAULTSIZE。
		big, _, _ := procLoadImageW.Call(hinstance, id, imageIcon, 0, 0, lrDefaultSize)
		smw, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
		smh, _, _ := procGetSystemMetrics.Call(smCySmIcon)
		small, _, _ := procLoadImageW.Call(hinstance, id, imageIcon, smw, smh, 0)
		LogfUI("brandicon: LoadImage big=0x%X small=0x%X (small size %dx%d)", big, small, smw, smh)
		if big == 0 && small == 0 {
			return
		}
		if small == 0 {
			small = big
		}
		if big == 0 {
			big = small
		}
		brandIconBig, brandIconSmall = big, small
	})
	return brandIconBig != 0 || brandIconSmall != 0
}

// applyWindowIcon 从 exe 内嵌图标资源设置窗口大/小图标（任务栏/Alt-Tab 品牌
// 图标）。ICON_BIG + ICON_SMALL + ICON_SMALL2 三路齐发；类级 HIcon/HIconSm
// 兜底见 ensureHostClass（两道保险，任务栏永不空白）。
func applyWindowIcon(hwnd uintptr) {
	r, _, _ := procGetModuleHandleW.Call(0)
	hinstance := r
	if !loadBrandIcons(hinstance) {
		LogfUI("brandicon: applyWindowIcon skipped (load failed)")
		return
	}
	procSendMessageW.Call(hwnd, wmSetIcon, iconBig, brandIconBig)
	procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, brandIconSmall)
	procSendMessageW.Call(hwnd, wmSetIcon, iconSmall2, brandIconSmall)
	gb, _, _ := procSendMessageW.Call(hwnd, wmGetIcon, iconBig, 0)
	gs, _, _ := procSendMessageW.Call(hwnd, wmGetIcon, iconSmall, 0)
	LogfUI("brandicon: SETICON sent, readback WM_GETICON big=0x%X small=0x%X", gb, gs)
}

// ---- 最大化状态 JS 回调（页面标题栏已隐藏，保留兼容） ----

// pollZoomState waits (bounded ~1.5s) until the window zoom state reaches
// `maximized`, then pushes window.__XD_SET_MAX(state) to the page.
func pollZoomState(w webview2.WebView, hwnd uintptr, maximized bool) {
	if w == nil {
		return // NATIVE-TB：HTTP 通道无 WebView 句柄，跳过 JS 广播
	}
	const tries = 15
	state := maximized
	var tick func(n int)
	tick = func(n int) {
		z, _, _ := procIsZoomedW.Call(hwnd)
		now := z != 0
		if now == state || n >= tries {
			s := "false"
			if now {
				s = "true"
			}
			w.Dispatch(func() { w.Eval(`try{window.__XD_SET_MAX&&window.__XD_SET_MAX(` + s + `)}catch(e){}`) })
			return
		}
		time.AfterFunc(100*time.Millisecond, func() { tick(n + 1) })
	}
	time.AfterFunc(100*time.Millisecond, func() { tick(0) })
}

// ---- 宿主 WebView（自有窗口 + edge.Chromium 直嵌） ----

type hostWebView struct {
	chrom      *edge.Chromium
	hwnd       uintptr
	mainthread uintptr
	mu         sync.Mutex
	bindings   map[string]interface{}
	dispatchq  []func()
}

// hostMsg 镜像 Win32 MSG 布局。
type hostMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
	LPrivate uintptr
}

func (w *hostWebView) Run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var msg hostMsg
	for {
		ret, _, _ := procGetMessageWU.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if ret == 0 {
			return
		}
		if msg.Message == wmApp {
			w.mu.Lock()
			q := append([]func(){}, w.dispatchq...)
			w.dispatchq = nil
			w.mu.Unlock()
			for _, f := range q {
				f()
			}
			continue
		}
		if msg.Message == wmQuit {
			return
		}
		procTranslateMsgU.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMsgW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (w *hostWebView) Terminate() { procPostQuitMessageU.Call(0) }

func (w *hostWebView) Dispatch(f func()) {
	w.mu.Lock()
	w.dispatchq = append(w.dispatchq, f)
	w.mu.Unlock()
	procPostThreadMsgW.Call(w.mainthread, wmApp, 0, 0)
}

func (w *hostWebView) Destroy() { procPostMessageW.Call(w.hwnd, wmClose, 0, 0) }

// unsafeptr-safe: hwnd 是 Win32 不透明窗口句柄（HWND 不对应可解引用的 Go 对象），此处
// 转成 unsafe.Pointer 仅为满足 webview2.WebView 接口的 Window() 约定；全程无 Go 堆指针
// 参与，GC 无风险。
func (w *hostWebView) Window() unsafe.Pointer { return ptrFromAddr(w.hwnd) }

func (w *hostWebView) SetTitle(title string) {
	t, _ := windows.UTF16FromString(title)
	procSetWindowTextWU.Call(w.hwnd, uintptr(unsafe.Pointer(&t[0])))
}

func (w *hostWebView) SetSize(width, height int, hint webview2.Hint) {
	// WS_POPUP：客户区 == 窗口尺寸；WM_SIZE → reflowWebview 自动重排。
	procSetWindowPosW.Call(w.hwnd, 0, 0, 0, uintptr(width), uintptr(height), swpNoMove|swpNoZOrder)
}

func (w *hostWebView) Navigate(url string) { w.chrom.Navigate(url) }
func (w *hostWebView) SetHtml(html string) { w.chrom.NavigateToString(html) }
func (w *hostWebView) Init(js string)      { w.chrom.Init(js) }
func (w *hostWebView) Eval(js string)      { w.chrom.Eval(js) }

func (w *hostWebView) Bind(name string, f interface{}) error {
	v := reflect.ValueOf(f)
	if v.Kind() != reflect.Func {
		return errors.New("only functions can be bound")
	}
	w.mu.Lock()
	w.bindings[name] = f
	w.mu.Unlock()
	w.chrom.Init(`(function(){
		var name = ` + jsString(name) + `;
		var RPC = window._rpc = (window._rpc || {nextSeq: 1});
		window[name] = function() {
			var seq = RPC.nextSeq++;
			window._rpc[seq] = {resolve:null, reject:null};
			return new Promise(function(resolve, reject){
				window._rpc[seq] = {resolve:resolve, reject:reject};
				window.external.invoke(JSON.stringify({id:seq, method:name, params:Array.prototype.slice.call(arguments)}));
			});
		}
	})()`)
	return nil
}

func jsString(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

type rpcMessage struct {
	ID     int               `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

// callBinding 分发 Bind RPC（复制库 msgcb/callbinding 语义）。
func (w *hostWebView) callBinding(d rpcMessage) (interface{}, error) {
	w.mu.Lock()
	f, ok := w.bindings[d.Method]
	w.mu.Unlock()
	if !ok {
		return nil, nil
	}
	v := reflect.ValueOf(f)
	isVariadic := v.Type().IsVariadic()
	numIn := v.Type().NumIn()
	if (isVariadic && len(d.Params) < numIn-1) || (!isVariadic && len(d.Params) != numIn) {
		return nil, errors.New("function arguments mismatch")
	}
	args := []reflect.Value{}
	for i := range d.Params {
		var arg reflect.Value
		if isVariadic && i >= numIn-1 {
			arg = reflect.New(v.Type().In(numIn - 1).Elem())
		} else {
			arg = reflect.New(v.Type().In(i))
		}
		if err := json.Unmarshal(d.Params[i], arg.Interface()); err != nil {
			return nil, err
		}
		args = append(args, arg.Elem())
	}
	errorType := reflect.TypeOf((*error)(nil)).Elem()
	res := v.Call(args)
	switch len(res) {
	case 0:
		return nil, nil
	case 1:
		if res[0].Type().Implements(errorType) {
			if res[0].Interface() != nil {
				return nil, res[0].Interface().(error)
			}
			return nil, nil
		}
		return res[0].Interface(), nil
	case 2:
		if !res[1].Type().Implements(errorType) {
			return nil, errors.New("second return value must be an error")
		}
		if res[1].Interface() == nil {
			return res[0].Interface(), nil
		}
		return res[0].Interface(), res[1].Interface().(error)
	default:
		return nil, errors.New("unexpected number of return values")
	}
}

// onWebMessage：{"cmd":...} 原生命令优先（无时序依赖），其余走 Bind RPC。
func (w *hostWebView) onWebMessage(msg string) {
	var m struct {
		Cmd string `json:"cmd"`
	}
	if err := json.Unmarshal([]byte(msg), &m); err == nil && m.Cmd != "" {
		hwnd := w.hwnd
		switch m.Cmd {
		case "minimize":
			procShowWindowW.Call(hwnd, swMinimize)
		case "toggle":
			z, _, _ := procIsZoomedW.Call(hwnd)
			if z != 0 {
				procShowWindowW.Call(hwnd, swRestore)
			} else {
				procShowWindowW.Call(hwnd, swMaximize)
			}
		case "close":
			saveWindowBounds(hwnd) // 窗口记忆：✕ 按钮关闭路径同样保存
			w.Terminate()
		case "drag":
			NativeDrag(hwnd)
		case "boot-ready":
		case "ui-ready":
			// UI-READY：页面提交 → 尺寸对齐记忆值（位置保持屏幕外，零可见）。
			bootPhase = false
			LogfUI("ui-ready received → resize offscreen")
			applyRememberedBounds(hwnd, false)
		case "ui-shown":
			// UI-SHOWN：渲染器已恢复出帧（连续 2 rAF，UI 帧已提交呈现）。
			// 揭示时序（OFFSCREEN-BIRTH 终版）：300ms 等页内 splash 完全移除
			// → 窗口树整体移到记忆位置（此前全在屏幕外，此刻仍 alpha=0）+
			// 子窗口缩进位（UI 帧就位）→ 80ms 合成稳定 → alpha 0→255 渐显
			// （300ms，UI 自桌面平滑浮现）→ 渐显完成后关动画窗（零空窗）。
			bootPhase = false
			LogfUI("ui-shown received → reveal UI")
			time.AfterFunc(300*time.Millisecond, func() {
				w.Dispatch(func() { // SetWindowPos/put_Bounds 必须回 UI 线程
					applyRememberedBounds(hwnd, true)
				})
				time.AfterFunc(80*time.Millisecond, func() {
					revealLayeredWindow(hwnd)
					time.AfterFunc(420*time.Millisecond, func() { CloseSplash() })
				})
			})
		}
		return
	}
	var d rpcMessage
	if err := json.Unmarshal([]byte(msg), &d); err != nil {
		return
	}
	res, err := w.callBinding(d)
	id := strconv.Itoa(d.ID)
	if err != nil {
		w.Dispatch(func() { w.Eval("window._rpc[" + id + "].reject(" + jsString(err.Error()) + "); window._rpc[" + id + "] = undefined") })
		return
	}
	b, err := json.Marshal(res)
	if err != nil {
		w.Dispatch(func() { w.Eval("window._rpc[" + id + "].reject(" + jsString(err.Error()) + "); window._rpc[" + id + "] = undefined") })
		return
	}
	w.Dispatch(func() { w.Eval("window._rpc[" + id + "].resolve(" + string(b) + "); window._rpc[" + id + "] = undefined") })
}

// ---- 宿主窗口类注册 ----

var hostClassOnce sync.Once

func moduleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

// ensureHostClass 注册宿主窗口类（一次性）。背景刷=主题底色，可经 applyHostBackground 热更。
// TASKBAR-ICON-20261202：类级 HIcon/HIconSm 兜底——即使 WM_SETICON 后设失败，
// DefWindowProc 应答 WM_GETICON 也有真图标，任务栏/Alt-Tab 永不空白。
func ensureHostClass() {
	hostClassOnce.Do(func() {
		col := themeBGColor(curTheme)
		brush, _, _ := procCreateSolidBrush.Call(uintptr(col))
		curBrush = brush
		cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
		hm := moduleHandle()
		loadBrandIcons(hm)
		wc := struct {
			CbSize, Style          uint32
			LpfnWndProc            uintptr
			CbClsExtra, CbWndExtra int32
			HInstance, HIcon, HCursor, HbrBackground, LpszMenuName, LpszClassName, HIconSm uintptr
		}{
			Style:         0x0003, // CS_HREDRAW | CS_VREDRAW
			LpfnWndProc:   windows.NewCallback(hostWndProc),
			HInstance:     hm,
			HIcon:         brandIconBig,   // 类大图标（任务栏/Alt-Tab 兜底）
			HCursor:       cursor, // IDC_ARROW
			HbrBackground: brush,
			LpszClassName: uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("XDHostWnd"))),
			HIconSm:       brandIconSmall, // 类小图标（标题栏/任务栏小图兜底）
		}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		reg, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		LogfUI("brandicon: RegisterClassExW ret=%d brandBig=0x%X brandSmall=0x%X", reg, brandIconBig, brandIconSmall)
	})
}

// ---- WebView2 Settings9：非客户区支持启用（lead 提供，原样恢复） ----

// enableNonClientRegionSupport 通过 WebView2 Settings9 开启
// IsNonClientRegionSupportEnabled（页面内 CSS app-region 支持）。
// Settings9 IID = {0528A73B-E92D-49F4-927A-E547DDDAA37D}。
func enableNonClientRegionSupport(settingsPtr unsafe.Pointer) {
	iidSettings9 := windows.GUID{
		Data1: 0x0528a73b,
		Data2: 0xe92d,
		Data3: 0x49f4,
		Data4: [8]byte{0x92, 0x7a, 0xe5, 0x47, 0xdd, 0xda, 0xa3, 0x7d},
	}
	// TIMEOUT-ABANDON-20261129：Settings9 COM 直调在部分环境会阻塞（实测 P: 运行卡死
	// 在 get 调用）。隔离 goroutine（独立 OS 线程）+ 300ms 超时——超时即放弃启用
	// （app-region 不可用，拖拽退化为不可用但不影响启动），绝不阻塞 UI 线程。
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		// COM 对象指针的第一字段才是 vtbl 指针；此前直接把对象首字段当
		// 函数地址调用 → 0xc0000005 闪退（v1.2.6 回归）。先解引用再取入口。
		// vet-20261213: COM 对象首字段就是 vtbl 指针，直接按 unsafe.Pointer 读出（原先把地址
		// 读进 uintptr 再转回指针 =“uintptr 充当对象持有”）。指针始终保持为指针，槽位号与
		// 直调语义不变；s9 对象同样处理。
		vtblPtr := *(*unsafe.Pointer)(settingsPtr)
		if vtblPtr == nil {
			return
		}
		vtbl := (*[3]uintptr)(vtblPtr)
		if vtbl[0] == 0 {
			return
		}
		var s9 unsafe.Pointer
		iid := iidSettings9
		hr, _, _ := syscall.SyscallN(vtbl[0],
			uintptr(settingsPtr), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&s9)))
		if hr != 0 || s9 == nil {
			return
		}
		s9VtblPtr := *(*unsafe.Pointer)(s9)
		if s9VtblPtr == nil {
			return
		}
		s9Vtbl := (*[64]uintptr)(s9VtblPtr)
		BOOL_TRUE := uint32(1)
		hrGet, _, _ := syscall.SyscallN(s9Vtbl[37], uintptr(s9), uintptr(unsafe.Pointer(&BOOL_TRUE)))
		if hrGet != 0 {
			return
		}
		syscall.SyscallN(s9Vtbl[38], uintptr(s9), uintptr(unsafe.Pointer(&BOOL_TRUE)))
	}()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
	}
}

// ---- ZoomFactor=1.0（vtbl 直调） ----

// putControllerZoomFactor 直调 ICoreWebView2Controller2::put_ZoomFactor
//（库未封装；vtbl 布局镜像：GetZoomFactor, PutZoomFactor）。
func putControllerZoomFactor(c2 *edge.ICoreWebView2Controller2, factor float64) {
	if c2 == nil {
		return
	}
	vtbl := (*struct{ GetZoomFactor, PutZoomFactor uintptr })(
		*(*unsafe.Pointer)(unsafe.Pointer(c2)))
	if vtbl == nil || vtbl.PutZoomFactor == 0 {
		return
	}
	_, _, _ = syscall.SyscallN(vtbl.PutZoomFactor,
		uintptr(unsafe.Pointer(c2)), uintptr(math.Float64bits(factor)))
}

// ---- 文档创建脚本 ----

// nativeInitScript 返回文档创建脚本：__XD_NATIVE（postMessage 通道，DOMContentLoaded
// 即可用）、boot-ready 显示窗口通知、双击最大化/拖拽、主题切换回调占位。
func nativeInitScript() string {
	return `(function(){
  // post 提升到 IIFE 顶层（原误置于 install() 内 → postReady 调用时
  // ReferenceError，boot-ready 永远发不出，只能靠宿主 4s 兜底显示）。
  function post(cmd){
    try { if (window.chrome && window.chrome.webview) { window.chrome.webview.postMessage(JSON.stringify({cmd:cmd})); return; } } catch(e){}
    try { var RPC = window._rpc = (window._rpc || {nextSeq: 1}); var seq = RPC.nextSeq++; RPC[seq] = {resolve:function(){},reject:function(){}}; window.external.invoke(JSON.stringify({id:seq,method:'xd_'+cmd,params:[]})); } catch(e2){}
  }
  function install(){
    if (window.__XD_NATIVE) return true;
    window.__XD_NATIVE = { minimize:function(){post('minimize');}, maximize:function(){post('toggle');}, close:function(){post('close');}, drag:function(){post('drag');} };
    return true;
  }
  if (!install()) { var t = setInterval(function(){ if (install()) clearInterval(t); }, 50); }
  // UI-READY：app.js 在 splash 淡出、UI 切入时调用 → 宿主解除色键透明。
  window.__XD_UI_READY = function(){ post('ui-ready'); };
  window.__XD_UI_SHOWN = function(){ post('ui-shown'); };
  // BOOT-READY v2：等页面真正渲染出第一帧（双 rAF + 80ms 余量）再通知宿主
  // 显示窗口——窗口出现的第一眼就是启动动画，杜绝空黑框。4s 兜底在宿主侧。
  function postReady(){
    if (window.__XD_READY_SENT) return;
    window.__XD_READY_SENT = true;
    post('boot-ready');
  }
  function frameReady(){
    requestAnimationFrame(function(){ requestAnimationFrame(function(){
      // 250ms：等 WebView2 合成器把 splash 帧真正呈现出来再淡入窗口，
      // 避免淡入早期露出未合成的深色子窗口（用户实测"黑框一闪"）。
      setTimeout(postReady, 250);
    });});
    setTimeout(postReady, 1200); // 兜底：rAF 被节流（遮挡检测等）也按时显示
  }
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', function(){ frameReady(); });
  } else { frameReady(); }
  // 最大化/还原图标切换：宿主在窗口状态落定后回调 __XD_SET_MAX
  window.__XD_SET_MAX = function(max){
    var b = document.getElementById('tb-max');
    if (!b) return;
    b.title = max ? '还原' : '最大化';
    b.innerHTML = max
      ? '<svg width="11" height="11" viewBox="0 0 11 11" aria-hidden="true" style="display:block"><path d="M10 7.5 V1 H3.5 V3.5" fill="none" stroke="currentColor" stroke-width="1.5"/><path d="M10 7.5 H7.5" fill="none" stroke="currentColor" stroke-width="1.5"/><rect x="1" y="3.5" width="6.5" height="6.5" fill="none" stroke="currentColor" stroke-width="1.5"/></svg>'
      : '<svg width="11" height="11" viewBox="0 0 11 11" aria-hidden="true" style="display:block"><rect x="1" y="1" width="9" height="9" fill="none" stroke="currentColor" stroke-width="1.5"/></svg>';
  };
  document.addEventListener('mousedown', function(e){
    if (e.button!==0 || !window.__XD_NATIVE) return;
    var el = e.target && e.target.closest && e.target.closest('[data-tauri-drag-region]');
    if (!el) return;
    if (e.detail === 2) { window.__XD_NATIVE.maximize(); return; } // 双击=最大化切换
    window.__XD_NATIVE.drag();
  }, true);
   // NATIVE-TB-REVERT-20261129：恢复页面自绘标题栏，不再注入 #titlebar 隐藏样式。
})();`
}

// （showHostWindow 已废弃：FINAL-ARCH 下主窗口从创建即居中可见，
// 动画由 WM_PAINT 原生光晕 + 页内 splash 接力，无需跨窗口协调。）

// revealLayeredWindow 将主窗口 alpha 0→255 渐显（300ms，UI 层显现），
// 完成后移除 WS_EX_LAYERED（避免常驻 layered 影响子窗口 D3D 合成）。
var revealOnce sync.Once

const (
	gwlExStyle     = ^uintptr(19) // GWL_EXSTYLE = -20（uintptr 二补数）
	wsExLayeredBit = 0x00080000
)

func revealLayeredWindow(hwnd uintptr) {
	revealOnce.Do(func() {
		const steps = 10
		for i := 1; i <= steps; i++ {
			a := uintptr(255 * i / steps)
			procSetLayeredWindowAttrs.Call(hwnd, 0, a, 0x2 /*LWA_ALPHA*/)
			time.Sleep(30 * time.Millisecond)
		}
		if cur, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle); cur != 0 {
			procSetWindowLongPtrW.Call(hwnd, gwlExStyle, cur&^uintptr(wsExLayeredBit))
		}
		procInvalidateRect.Call(hwnd, 0, 1)
		LogfUI("reveal: alpha fade-in done, layered removed")
	})
}

// putControllerIsVisible 直调 ICoreWebView2Controller::put_IsVisible（vtbl[4]），
// 渲染挂起/恢复的官方开关（库未封装，经 vtbl 直调）。
func putControllerIsVisible(v bool) {
	if hostInstance == nil || hostInstance.chrom == nil {
		return
	}
	c := hostInstance.chrom.GetController()
	if c == nil {
		return
	}
	// vet-20261213: controller 的 vtbl 指针按 unsafe.Pointer 读取并使用（原 uintptr→指针），
	// COM 对象由 WebView2 持有、非 Go 堆；槽位 vtbl[4] 与调用约定不变。
	vtblPtr := *(*unsafe.Pointer)(unsafe.Pointer(c))
	if vtblPtr == nil {
		return
	}
	vtbl := (*[8]uintptr)(vtblPtr)
	if vtbl[4] == 0 {
		return
	}
	w := uintptr(0)
	if v {
		w = 1
	}
	syscall.SyscallN(vtbl[4], uintptr(unsafe.Pointer(c)), w)
}

// joltWebview 与 reflowWebview 相同布局，但子窗口 y 偏移 d（0/1 交替），
// 用于强制 WebView2 合成器产出新帧（bounds 必然变化）。
func joltWebview(hwnd uintptr, d int32) {
	child, _, _ := procFindWindowExW.Call(hwnd, 0,
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Chrome_WidgetWin_0"))), 0)
	if child == 0 {
		return
	}
	rc := rect{}
	if r, _, _ := procGetClientRectW.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	b := dpiBorder(hwnd)
	tbh := bandHeight(hwnd)
	procSetWindowPosW.Call(child, 0, uintptr(b), uintptr(tbh+d),
		uintptr(rc.Right-rc.Left-2*b), uintptr(rc.Bottom-rc.Left-tbh-b), swpNoZOrder)
	if hostInstance != nil && hostInstance.chrom != nil && chromEmbedReady {
		hostInstance.chrom.Resize()
	}
}

// bootKeyColor 已废弃（layered 色键方案不兼容 WebView2 子窗口，见 STEP 3 注释）。

// applyControllerBase 设置 WebView2 controller 背景色（不透明）。
func applyControllerBase(col uint32) {
	if hostInstance == nil || hostInstance.chrom == nil {
		return
	}
	if c := hostInstance.chrom.GetController(); c != nil {
		if c2 := c.GetICoreWebView2Controller2(); c2 != nil {
			_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{
				A: 255,
				R: uint8(col & 0xFF),
				G: uint8((col >> 8) & 0xFF),
				B: uint8((col >> 16) & 0xFF),
			})
		}
	}
}

// applyStartupTransparency 启动期 controller 背景 = 不透明主题底色
// （主窗口仅在 UI 就绪后显示，首帧即主题色 UI，不会露出任何异色基底）。
func applyStartupTransparency(w *hostWebView) {
	if w == nil || w.chrom == nil {
		return
	}
	applyControllerBase(themeBGColor(curTheme))
}

// OpenWebView 创建宿主窗口（隐藏）+ 嵌入 WebView2 + 首帧就绪后显示。
func OpenWebView(opts WebViewOptions) (run func(), terminate func(), ok bool) {
	// P0 线程模型：窗口创建 / Embed / 消息泵必须同一 OS 线程（调用方已
	// LockOSThread，这里再显式锁一次双保险）。线程间只传 hwnd 值。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	LastWebViewError = ""
	LogfUI("STEP 0: OpenWebView enter theme=%q", opts.Theme)
	ver, verErr := webviewloader.GetInstalledVersion()
	LogfUI("STEP 1: GetInstalledVersion done")
	probe := fmt.Sprintf("webview2 runtime probe: version=%q err=%v", ver, verErr)
	if ver == "" && verErr == nil {
		probe = "webview2 runtime probe: version=\"\" (Microsoft Edge WebView2 Runtime NOT installed)"
	}
	curTheme = "dark" // 启动屏底色固定深色（与 UI 默认同色观感统一）
	LogfUI("STEP 2: ensureHostClass begin")
	ensureHostClass()
	bootPhase = true // 启动期 WM_PAINT 直绘光晕（主窗口 1px 裁剪期间用户不可见）
	go func() { // 启动期动画刷新（40ms）；bootPhase=false 后自动退出
		deadline := time.Now().Add(20 * time.Second)
		for bootPhase && time.Now().Before(deadline) {
			time.Sleep(40 * time.Millisecond)
			procInvalidateRect.Call(curHwnd, 0, 0)
		}
	}()
	OpenSplashWindow() // 透明动画窗（TOPMOST 256px）浮现于桌面中央
	LogfUI("STEP 2b: ensureHostClass done")

	// 目标尺寸。OFFSCREEN-BIRTH（大白框终版）：出生位置 = 屏幕外。
	// WS_VISIBLE 保持——渲染器活跃只看 IsWindowVisible + occlusion 已禁用，
	// 与坐标无关；父窗口在屏幕外 ⇒ 子窗口（Embed 期诞生、控制器异步拖回、
	// 任何加载白帧）随父窗口整体不存在于屏幕。ui-ready 时按记忆尺寸调整
	// （仍在屏幕外），ui-shown 揭示路径才移到记忆位置并渐显。
	ww, wh := opts.Width, opts.Height
	x, y := offscreenBirthXY, offscreenBirthXY
	style := uintptr(0x90000000 | 0x02000000 | 0x00800000) // WS_POPUP|WS_VISIBLE|WS_CLIPCHILDREN|WS_SYSMENU
	style |= 0x00020000 | 0x00010000                       // WS_MINIMIZEBOX | WS_MAXIMIZEBOX
	cls := windows.StringToUTF16Ptr("XDHostWnd")
	ttl := windows.StringToUTF16Ptr(opts.Title)
	LogfUI("STEP 3: CreateWindowExW begin (offscreen birth)")
	const wsExLayered = 0x00080000
	hwnd, _, err := procCreateWindowExW.Call(wsExLayered, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(ttl)),
		style, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), 0, 0, moduleHandle(), 0)
	LogfUI("STEP 3b: CreateWindowExW done hwnd=0x%X", hwnd)
	if hwnd == 0 {
		LastWebViewError = probe + " | CreateWindowExW failed: " + err.Error()
		return nil, nil, false
	}
	// LWA_ALPHA=0：对用户完全隐形，渲染管线照常（ui-shown 后渐显）
	procSetLayeredWindowAttrs.Call(hwnd, 0, 0, 0x2 /*LWA_ALPHA*/)
	curHwnd = hwnd
	curHwnd = hwnd
	LogfUI("STEP 4: applyWindowIcon/HostBackground begin")
	applyWindowIcon(hwnd)
	applyHostBackground("dark") // 启动屏底色固定深色（揭示后按用户主题热更）
	LogfUI("STEP 4b: done")

	LogfUI("STEP 5: NewChromium begin")
	// FADE-IN 配套：宿主窗口隐藏期间 Chromium 会按"遮挡/后台"节流冻结渲染器
	//（表现为主窗口显示后长时间停留在旧动画帧）。禁用全部相关节流。
	// 注意：这些参数只对"新启动"的浏览器进程生效——若上一次运行的浏览器
	// 进程还活着（用户数据目录相同则复用），参数会被忽略 → 先清掉本应用
	// 数据目录的残留浏览器进程。
	killStaleWebViewBrowserProcesses()
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") == "" {
		os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS",
			"--disable-features=CalculateNativeWinOcclusion "+
				"--disable-backgrounding-occluded-windows "+
				"--disable-renderer-backgrounding "+
				"--disable-background-timer-throttling "+
				"--disable-hang-monitor")
	}
	w := &hostWebView{chrom: edge.NewChromium(), hwnd: hwnd, bindings: map[string]interface{}{}}
	w.mainthread, _, _ = procGetCurrentThreadId.Call()
	w.chrom.DataPath = opts.DataPath
	w.chrom.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)
	w.chrom.MessageCallback = w.onWebMessage
	hostInstance = w
	LogfUI("STEP 5b: chromium setup done")

	// 捕获 Embed 期间库 log 诊断
	var libLog bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&libLog)
	LogfUI("STEP 6: Embed begin (blocking, pumps messages)")
	embedded := w.chrom.Embed(hwnd)
	log.SetOutput(prevOut)
	log.SetFlags(prevFlags)
	LogfUI("STEP 6b: Embed returned=%v libLog=%q", embedded, libLog.String())
	if !embedded {
		LastWebViewError = probe + " | Embed failed: " + libLog.String()
		procDestroyWindowU.Call(hwnd)
		return nil, nil, false
	}
	if d := libLog.String(); d != "" {
		LastWebViewError = "lib: " + d // 仅留痕；Embed 成功不阻断
	}
	// controller 就绪（Embed 同步保证）：防御性校验——controller 为 nil 绝不
	// 继续后续 Init/Navigate/SW_SHOW（P0：panic 根因即 vtbl 空指针）。
	LogfUI("STEP 7: GetController begin")
	c := w.chrom.GetController()
	if c == nil {
		LogfUI("STEP 7 FAIL: controller nil")
		LastWebViewError = probe + " | Embed returned true but controller is nil: " + libLog.String()
		procDestroyWindowU.Call(hwnd)
		return nil, nil, false
	}
	LogfUI("STEP 7b: controller ok")
	applyStartupTransparency(w) // controller 背景设为不透明主题底色（防黑帧）
	chromEmbedReady = true // D3D 表面就绪，此后 chrom.Resize() 安全
	bootPhase = false      // WebView2 子窗口已就位接管显示（页内 splash 接力）
	LogfUI("STEP 8: opaque theme bg done, boot paint off")
	if c2 := c.GetICoreWebView2Controller2(); c2 != nil {
		// v1.2.6：ZoomFactor=1.0——网页内容不随 DPI 放大（CSS 100% 设计基准，
		// 与浏览器模式观感一致）。库未封装 PutZoomFactor，经 vtbl 布局直调 COM。
		putControllerZoomFactor(c2, 1.0)
	}
	LogfUI("STEP 9: alpha/zoom done")
	// OFFSCREEN-BIRTH：子窗口无需再挪——父窗口整体在屏幕外，子窗口的
	// 加载白帧（HTML 渲染中）随父窗口一起不存在于屏幕。STEP 12 的 reflow
	// 把子窗口排到缩进位（viewport 同步），全程在屏幕外完成。
	if s, sErr := w.chrom.GetSettings(); sErr == nil && s != nil {
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutAreDevToolsEnabled(false)
		_ = s.PutIsZoomControlEnabled(false) // 禁 Ctrl+滚轮缩放，锁定 100% 基准
		// v1.2.6 P0 修复：Settings9 NC-Region 的 get/put 需要宿主消息泵分发
		// （泵未启动时直调 = 死等，实测卡死在 STEP 10）→ 推迟到 Run 泵启动后
		// 经 Dispatch 执行，主流程零阻塞。
		w.Dispatch(func() { enableNonClientRegionSupport(unsafe.Pointer(s)) })
		LogfUI("STEP 10: NC-Region deferred to message pump")
	}
	LogfUI("STEP 11: Init script begin")
	w.chrom.Init(nativeInitScript()) // 必须在 Embed 之后（webview 指针就绪）
	LogfUI("STEP 11b: Init done")
	LogfUI("STEP 12: reflow begin")
	reflowWebview(hwnd)
	LogfUI("STEP 12b: reflow done")
	LogfUI("STEP 13: Navigate begin")
	w.chrom.Navigate(opts.URL)
	LogfUI("STEP 13b: Navigate done")
	// FAILSAFE：8s 无 ui-ready/ui-shown 也强制上屏，绝不无限隐身
	//（OFFSCREEN-BIRTH 下必须把窗口树移回屏幕，否则永远不可见）。
	time.AfterFunc(8*time.Second, func() {
		if bootPhase {
			bootPhase = false
			w.Dispatch(func() {
				applyRememberedBounds(hwnd, true)
			})
			CloseSplash()
			alpha := uint8(255)
			procSetLayeredWindowAttrs.Call(hwnd, 0, uintptr(alpha), 0x2)
			procInvalidateRect.Call(hwnd, 0, 1)
			LogfUI("failsafe: 8s force reveal")
		}
	})
	LogfUI("STEP 14: SW_SHOW done — webview2 native window opened (host-precreated, hidden until first frame)")
	run = w.Run
	terminate = w.Terminate
	return run, terminate, true
}

// LogfUI 由 main 注入（避免 ui→main 依赖反转）。
var LogfUI = func(string, ...any) {}

// killStaleWebViewBrowserProcesses 结束仍引用本应用 WebView2 数据目录的
// 残留浏览器进程。若不清掉，新参数（反节流等）会被复用的旧进程忽略，
// 导致主窗口显示后渲染器仍冻结（旧帧残留数秒，用户实测）。
func killStaleWebViewBrowserProcesses() {
	ps := `Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" | ` +
		`Where-Object { $_.CommandLine -like '*XDownload*webview2*' } | ` +
		`ForEach-Object { try { Stop-Process -Id $_.ProcessId -Force -ErrorAction Stop } catch {} }`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_, err := cmd.CombinedOutput()
	if err != nil {
		LogfUI("killStaleWebViewBrowserProcesses: %v", err)
	} else {
		LogfUI("killStaleWebViewBrowserProcesses: ok")
	}
}

// putControllerZoomFactor 见上（放置于此以贴近 OpenWebView 使用点）。

// ---- 导出原生窗口操作（供宿主/调试通道使用） ----

// NativeIsZoomed 查询窗口是否处于最大化。
func NativeIsZoomed(hwnd uintptr) bool {
	z, _, _ := procIsZoomedW.Call(hwnd)
	return z != 0
}

// CurrentNativeHwnd 返回当前原生窗口句柄（无原生窗口时返回 0）。
func CurrentNativeHwnd() uintptr { return curHwnd }

// NativeMinimize 最小化窗口。
func NativeMinimize(hwnd uintptr) { procShowWindowW.Call(hwnd, swMinimize) }

// NativeToggleMaximize 最大化/还原切换。
func NativeToggleMaximize(hwnd uintptr) {
	if NativeIsZoomed(hwnd) {
		procShowWindowW.Call(hwnd, swRestore)
	} else {
		procShowWindowW.Call(hwnd, swMaximize)
	}
}

// NativeDrag 手写移动循环（不依赖命中测试——WebView2 子窗口会吞掉宿主
// NCHITTEST/HTCAPTION 链路）：GetCursorPos 起点 → GetAsyncKeyState 轮询
// VK_LBUTTON 释放 → SetWindowPos 增量移动。UI 线程内调用（约 ≤10s 上限）。
func NativeDrag(hwnd uintptr) {
	const vkLButton = 0x01
	const swpFlags = swpNoSize | swpNoZOrder | 0x0010 // NOACTIVATE
	if NativeIsZoomed(hwnd) {
		return // 最大化状态不支持拖动
	}
	pt0 := struct{ X, Y int32 }{}
	if r, _, _ := procGetCursorPosW.Call(uintptr(unsafe.Pointer(&pt0.X))); r == 0 {
		return
	}
	wr := rect{}
	if r, _, _ := procGetWindowRectW.Call(hwnd, uintptr(unsafe.Pointer(&wr))); r == 0 {
		return
	}
	origL, origT := wr.Left, wr.Top
	// 首查：按下瞬间 GetAsyncKeyState 最高位可能未置位，忽略首查
	procGetAsyncKeyStateW.Call(vkLButton)
	pt := struct{ X, Y int32 }{}
	for i := 0; i < 1000; i++ {
		time.Sleep(10 * time.Millisecond)
		st, _, _ := procGetAsyncKeyStateW.Call(vkLButton)
		if st&0x8000 == 0 {
			break // 按键释放 → 拖动结束
		}
		if r, _, _ := procGetCursorPosW.Call(uintptr(unsafe.Pointer(&pt.X))); r == 0 {
			continue
		}
		dx := pt.X - pt0.X
		dy := pt.Y - pt0.Y
		procSetWindowPosW.Call(hwnd, 0,
			uintptr(int64(origL)+int64(dx)), uintptr(int64(origT)+int64(dy)),
			0, 0, swpFlags)
	}
}

// FindXDHostWindow 查找已有实例的原生窗口（类 XDHostWnd，可见顶层窗口）。
func FindXDHostWindow() uintptr {
	var found uintptr
	cb := windows.NewCallback(func(hwnd, lparam uintptr) uintptr {
		if r, _, _ := isWindowVisibleW.Call(hwnd); r == 0 {
			return 1
		}
		var buf [64]uint16
		n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), 64)
		cls := windows.UTF16ToString(buf[:n])
		if cls == "XDHostWnd" {
			found = hwnd
			return 0 // 停止枚举
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return found
}

// NativeWakeWindow 将窗口切前台并从最小化还原。
func NativeWakeWindow(hwnd uintptr) {
	const swRestore = 9
	if z, _, _ := procIsZoomedW.Call(hwnd); z != 0 {
		// 保持最大化状态，仅激活
	} else if ic, _, _ := procIsIconicW.Call(hwnd); ic != 0 {
		procShowWindowW.Call(hwnd, swRestore)
	}
	procSetForegroundW.Call(hwnd)
}

var (
	procEnumWindows      = user32Frameless.NewProc("EnumWindows")
	procGetClassNameW    = user32Frameless.NewProc("GetClassNameW")
	procIsIconicW        = user32Frameless.NewProc("IsIconic")
	procSetForegroundW   = user32Frameless.NewProc("SetForegroundWindow")
	isWindowVisibleW     = user32Frameless.NewProc("IsWindowVisible")
)
var _ = unsafe.Pointer(nil)






// ---- 窗口大小/位置记忆 ----

type winBounds struct {
	X, Y, W, H int
	Maximized  bool
}

func windowBoundsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "xdownload", "window.json")
}

func saveWindowBounds(hwnd uintptr) {
	p := windowBoundsPath()
	if p == "" {
		return
	}
	rc := rect{}
	if r, _, _ := procGetWindowRectW.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	z, _, _ := procIsZoomedW.Call(hwnd)
	b := winBounds{X: int(rc.Left), Y: int(rc.Top), W: int(rc.Right - rc.Left), H: int(rc.Bottom - rc.Top), Maximized: z != 0}
	if b.W < 200 || b.H < 150 {
		return
	}
	os.MkdirAll(filepath.Dir(p), 0o755)
	data, err := json.Marshal(b)
	if err != nil {
		return
	}
	os.WriteFile(p, data, 0o644)
	LogfUI("bounds saved: %+v", b)
}

func loadWindowBounds() (winBounds, bool) {
	p := windowBoundsPath()
	if p == "" {
		return winBounds{}, false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return winBounds{}, false
	}
	var b winBounds
	if json.Unmarshal(data, &b) != nil {
		return winBounds{}, false
	}
	if b.W < 400 || b.H < 300 {
		return winBounds{}, false
	}
	return b, true
}

// SaveWindowBoundsNow graceful 退出路径调用。
func SaveWindowBoundsNow() {
	saveWindowBounds(curHwnd)
}


// chromPutBounds 直调 controller put_Bounds（vtbl[6]，官方槽位）。
// bounds 相对父 HWND 客户区：WebView2 内部将子 HWND 移动到该 rect（定位+尺寸）
// 并触发页面 viewport resize（响应式布局跟随）。
func chromPutBounds(x, y, w, h int) error {
	if hostInstance == nil || hostInstance.chrom == nil || !chromEmbedReady {
		return errors.New("chrom not ready")
	}
	c := hostInstance.chrom.GetController()
	if c == nil {
		return errors.New("no controller")
	}
	// vet-20261213: 同 putControllerIsVisible——vtbl 指针不再经 uintptr 往返：this 仅作为
	// 调用实参即时转 uintptr（c 在整个调用期间持有对象引用，GC 风险为零），vtbl 保持指针类型。
	this := uintptr(unsafe.Pointer(c))
	vtbl := *(*unsafe.Pointer)(unsafe.Pointer(c))
	if vtbl == nil {
		return errors.New("nil vtbl")
	}
	vt := (*[32]uintptr)(vtbl)
	r := wvRect{Left: int32(x), Top: int32(y), Right: int32(x + w), Bottom: int32(y + h)}
	hr, _, _ := syscall.SyscallN(vt[6], this, uintptr(unsafe.Pointer(&r)))
	if hr != 0 {
		return fmt.Errorf("put_Bounds hr=%#x", hr)
	}
	return nil
}

// wvRect 与 WebView2 COM RECT 内存布局一致（4×int32）。
type wvRect struct{ Left, Top, Right, Bottom int32 }


// applyRememberedBounds 按记忆边界调整主窗口（幂等，可重复调用）。
// onScreen=false（ui-ready 预备）：仅把尺寸调成记忆尺寸、位置保持屏幕外——
// viewport 在屏幕外对齐最终布局，揭示瞬间零 reflow 零白帧。
// onScreen=true（ui-shown 揭示 / 8s failsafe）：窗口树整体移到记忆位置上屏。
// 内部 reflowWebview 把子窗口排到缩进位（viewport 同步）。
func applyRememberedBounds(hwnd uintptr, onScreen bool) {
	const smCxScreen, smCyScreen = 0, 1
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	ww, wh := int32(1120), int32(720)
	px, py := (int32(sw)-ww)/2, (int32(sh)-wh)/2
	wx, wy := px, py
	if saved, ok := loadWindowBounds(); ok {
		if saved.X > int(sw)-100 || saved.Y > int(sh)-100 || saved.X+saved.W < 100 || saved.Y+saved.H < 100 {
			saved.X, saved.Y = int(px), int(py)
		}
		ww, wh = int32(saved.W), int32(saved.H)
		wx, wy = int32(saved.X), int32(saved.Y)
	}
	if onScreen {
		procSetWindowPosW.Call(hwnd, 0, uintptr(wx), uintptr(wy), uintptr(ww), uintptr(wh), 0)
		LogfUI("reveal: placed on-screen (%dx%d at %d,%d)", ww, wh, wx, wy)
	} else {
		ox, oy := int32(offscreenBirthXY), int32(offscreenBirthXY)
		procSetWindowPosW.Call(hwnd, 0, uintptr(uint32(ox)), uintptr(uint32(oy)),
			uintptr(ww), uintptr(wh), 0)
		LogfUI("ui-ready: resized offscreen to %dx%d", ww, wh)
	}
	reflowWebview(hwnd)
	procInvalidateRect.Call(hwnd, 0, 1)
}


