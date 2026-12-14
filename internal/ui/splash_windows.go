// splash_windows.go — NATIVE-SPLASH（GDI 版，终极形态）
//
// 独立原生 TOPMOST 窗口呈现启动光晕动画。渲染方式：每帧 BitBlt 实时桌面
// → DIB → CPU 叠加光环（premultiplied 混合）→ BitBlt 回窗口 DC。
// 【不使用 ULW per-pixel alpha】——该机制在部分机器/驱动上 alpha 通道被
// 忽略（用户实测黑底方块根因）。渐隐使用 SetLayeredWindowAttributes
// 整窗 alpha（LWA_ALPHA，XP 时代基础分层功能，所有环境可靠）。
package ui

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32Splash        = windows.NewLazySystemDLL("user32.dll")
	gdi32Splash         = windows.NewLazySystemDLL("gdi32.dll")
	procUpdateLayeredW  = user32Splash.NewProc("UpdateLayeredWindow")
	procUpdateLayeredIndW = user32Splash.NewProc("UpdateLayeredWindowInd")
	procGetDCS          = user32Splash.NewProc("GetDC")
	procReleaseDCS      = user32Splash.NewProc("ReleaseDC")
	procShowWindowS     = user32Splash.NewProc("ShowWindow")
	procCreateWindowExS = user32Splash.NewProc("CreateWindowExW")
	procRegisterClassS  = user32Splash.NewProc("RegisterClassExW")
	procDestroyWindowS  = user32Splash.NewProc("DestroyWindow")
	procPostMessageSpl  = user32Splash.NewProc("PostMessageW")
	procPaintDesktopSpl = user32Splash.NewProc("PaintDesktop")
	procGetSystemMetricsS = user32Splash.NewProc("GetSystemMetrics")
	procDefWindowProcSpl  = user32Splash.NewProc("DefWindowProcW")
	procSetWindowPosSpl   = user32Splash.NewProc("SetWindowPos")
	procSetLayeredWinSpl  = user32Splash.NewProc("SetLayeredWindowAttributes")
	procGetWindowLongSpl  = user32Splash.NewProc("GetWindowLongPtrW")
	procSetWindowLongSpl  = user32Splash.NewProc("SetWindowLongPtrW")
	procCreateCompatDCS   = gdi32Splash.NewProc("CreateCompatibleDC")
	procDeleteDCS         = gdi32Splash.NewProc("DeleteDC")
	procCreateDIBSectionS = gdi32Splash.NewProc("CreateDIBSection")
	procSelectObjectS     = gdi32Splash.NewProc("SelectObject")
	procDeleteObjectS     = gdi32Splash.NewProc("DeleteObject")
	procBitBltSpl         = gdi32Splash.NewProc("BitBlt")
	procPeekMessageSpl    = user32Splash.NewProc("PeekMessageW")
	procTranslateMsgSpl   = user32Splash.NewProc("TranslateMessage")
	procDispatchMsgSpl    = user32Splash.NewProc("DispatchMessageW")
	procInvalidateRectSpl = user32Splash.NewProc("InvalidateRect")
)
// loadLogo 加载官网品牌 LOGO（icon.png 透明底）缩放 72x72 供动画窗绘制。

// logoRGBA：官网品牌 LOGO 缩放后的 RGBA。
var (
	logoOnce    sync.Once
	logoRGBA    []byte
	logoW, logoH int32 = 72, 72
)

func loadLogo() {
	logoOnce.Do(func() {
		img, err := png.Decode(bytes.NewReader(logoPNG))
		if err != nil {
			LogfUI("splash: logo decode failed: %v", err)
			return
		}
		dst := image.NewRGBA(image.Rect(0, 0, int(logoW), int(logoH)))
		srcB := img.Bounds()
		sx, sy := float64(srcB.Dx())/float64(logoW), float64(srcB.Dy())/float64(logoH)
		for y := 0; y < int(logoH); y++ {
			for x := 0; x < int(logoW); x++ {
				sx0 := int(float64(x) * sx)
				sy0 := int(float64(y) * sy)
				r, g, b, a := img.At(srcB.Min.X+sx0, srcB.Min.Y+sy0).RGBA()
				o := (y*int(logoW) + x) * 4
				dst.Pix[o+0] = byte(r >> 8)
				dst.Pix[o+1] = byte(g >> 8)
				dst.Pix[o+2] = byte(b >> 8)
				dst.Pix[o+3] = byte(a >> 8)
			}
		}
		// BRAND-ICON-20261204：去掉旧版"蓝色系→品牌紫"整体色调映射——
		// 该映射写于 icon.png 还是蓝色系的时期；现品牌图标已是官方配色
		// （紫色下载箭头 + 绿色进度条底座），再映射会把绿色横杠也染成
		// 紫色（用户反馈：启动动画 LOGO 少了绿色横杠）。logo_data.go
		// 内嵌字节已核对 = 当前 icon.png（SHA256 c83738b0…），原色直绘
		// 即与程序图标/标题栏/官网完全一致。
		logoRGBA = dst.Pix
	})
}

// splash 常量
const (
	splashSize    = 1120          // 窗口宽（与主窗口一致，全尺寸覆盖）
	splashH       = 720           // 窗口高
	splashHaloR   = 50.0          // 呼吸环基准半径（scale=1）
	splashSigma   = 2.6           // 环带宽（高斯 σ）
	splashPeriod  = 1.9           // 呼吸周期（s），与页面 haloBreathe 一致
	splashStagger = 0.63          // 环间相位差
	splashMaxLife = 8 * time.Second
	splashFadeMs  = 400           // 整窗 alpha 渐隐时长（揭示下层 UI）
)

var (
	splashOnce   sync.Once
	splashHwnd   uintptr
	splashCancel chan struct{}
	splashStopOne sync.Once

	// 共享帧（渲染线程写 / WM_PAINT 读）
	frameMu   sync.Mutex
	frameBits []byte
	frameW    int32
	frameH    int32
)

// OpenSplashWindow 创建并显示原生启动动画窗口（幂等，进程级一次）。
func OpenSplashWindow() {
	splashOnce.Do(func() {
		splashCancel = make(chan struct{})
		go runSplash()
	})
}

// CloseSplash 关闭启动动画窗口（整窗 alpha 渐隐后销毁；双保险：channel + WM_CLOSE）。
func CloseSplash() {
	if splashCancel != nil {
		splashStopOne.Do(func() { close(splashCancel) })
	}
	if h := splashHwnd; h != 0 {
		procPostMessageSpl.Call(h, 0x0010, 0, 0) // WM_CLOSE（跨线程安全）
	}
}

func splashModuleHandle() uintptr { return moduleHandle() }

	type msgSplash struct{ Hwnd uintptr; Message uint32; WParam, LParam uintptr; Time uint32; Pt pointSplash }
type pointSplash struct{ X, Y int32 }
type sizeSplash struct{ X, Y int32 }
type blendFuncSplash struct{ BlendOp, BlendFlags, SrcConstantAlpha, AlphaFormat uint8 }

	type ulwIndSplash struct {
		Flags  uint32
		_      uint32
		HdcDst uintptr
		Dst    pointSplash
		Size   sizeSplash
		HdcSrc uintptr
		Src    pointSplash
		CrKey  uint32
		_      uint32
		Blend  blendFuncSplash
	}
type bmpHeaderSplash struct {
	Size, Width, Height    int32
	Planes, BitCount       uint16
	Compression, SizeImage uint32
	XPPM, YPPM             int32
	ClrUsed, ClrImportant  uint32
}

type bmpInfoSplash struct {
	Header bmpHeaderSplash
	Colors [1]uint32
}

// splashDefWndProc WM_PAINT：把共享帧 BitBlt 到窗口（覆盖/移动后的重绘）。
func splashDefWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	const wmPaint = 0x000F
	if msg == wmPaint {
		ps := struct {
			hdc                  uintptr
			fErase               uint32
			rcPaint              rect
			fRestore, fIncUpdate uint32
			_                    [52]byte
		}{}
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			frameMu.Lock()
			if len(frameBits) == int(frameW*frameH*4) {
				hdr := bmpInfoSplash{}
				hdr.Header.Size = int32(unsafe.Sizeof(hdr.Header))
				hdr.Header.Width = frameW
				hdr.Header.Height = -frameH
				hdr.Header.Planes = 1
				hdr.Header.BitCount = 32
				sdc, _, _ := procGetDCS.Call(hwnd)
				if sdc != 0 {
					memDC, _, _ := procCreateCompatDCS.Call(sdc)
					if memDC != 0 {
						// vet-20261213: bits 是 CreateDIBSection 返回的 DIB 像素区地址，改以
						// unsafe.Pointer 持有（原为 uintptr）。该内存由 GDI 分配、非 Go 堆（GC
						// 不移动也不回收），但把地址存成 uintptr 再转回指针正是 vet unsafeptr 所指
						// 的“uintptr 充当对象持有”形态；改持指针后 WM_PAINT 重绘路径的 Win32
						// 调用语义完全不变（&bits 出参同为指针宽度）。
						var bits unsafe.Pointer
						hbmp, _, _ := procCreateDIBSectionS.Call(memDC, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
						if hbmp != 0 && bits != nil {
							old, _, _ := procSelectObjectS.Call(memDC, hbmp)
							copy((*[1 << 28]byte)(bits)[:], frameBits)
							procBitBltSpl.Call(hdc, 0, 0, uintptr(frameW), uintptr(frameH), memDC, 0, 0, 0x00CC0020)
							procSelectObjectS.Call(memDC, old)
						}
						procDeleteObjectS.Call(hbmp)
					}
					procReleaseDCS.Call(hwnd, sdc)
				}
			}
			frameMu.Unlock()
			procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	}
	r, _, _ := procDefWindowProcSpl.Call(hwnd, msg, wParam, lParam)
	return r
}

func runSplash() {
	// DestroyWindow 必须在创建线程调用 → goroutine 全程锁线程。
	runtime.LockOSThread()
	defer func() {
		if r := recover(); r != nil {
			LogfUI("splash PANIC: %v", r)
		}
	}()
	defer runtime.UnlockOSThread()
	defer func() { splashHwnd = 0 }()

	type wcx struct {
		CbSize, Style                                                                   uint32
		LpfnWndProc                                                                     uintptr
		CbClsExtra, CbWndExtra                                                          int32
		HInstance, HIcon, HCursor, HbrBackground, LpszMenuName, LpszClassName, HIconSm uintptr
	}
	clsName := windows.StringToUTF16Ptr("XDSplashWnd")
	wc := wcx{
		Style:         0,
		LpfnWndProc:   windows.NewCallback(splashDefWndProc),
		LpszClassName: uintptr(unsafe.Pointer(clsName)),
		HInstance:     splashModuleHandle(),
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	procRegisterClassS.Call(uintptr(unsafe.Pointer(&wc))) // 已注册时失败可忽略

	const (
		wsPopup        = 0x90000000
		wsExTopMost    = 0x00000008
		wsExTool       = 0x00000080
		wsExNoActivate = 0x08000000
		swShowNA       = 8
	)
	const wsExLayeredUlw = 0x00080000
	exStyle := uintptr(wsExTopMost | wsExTool | wsExNoActivate | wsExLayeredUlw) // ULW 需 WS_EX_LAYERED
	swm, _, _ := procGetSystemMetricsS.Call(0)
	shm, _, _ := procGetSystemMetricsS.Call(1)
	// 精确出现在窗口将出现的位置；无记忆则屏幕中心默认尺寸。
	sw32, sh32 := int32(swm), int32(shm)
	pw, ph := splashSize, splashH
	bx, by := int(sw32-int32(pw))/2, int(sh32-int32(ph))/2
	if b, ok := loadWindowBounds(); ok {
		pw, ph = b.W, b.H
		bx, by = b.X, b.Y
		LogfUI("splash: memory bounds (%d,%d) %dx%d", b.X, b.Y, b.W, b.H)
	} else {
		LogfUI("splash: no memory bounds (default center)")
	}
	px, py := uintptr(int32(bx)), uintptr(int32(by))
	hwnd, _, _ := procCreateWindowExS.Call(exStyle, uintptr(unsafe.Pointer(clsName)), 0,
		wsPopup, px, py, uintptr(pw), uintptr(ph), 0, 0, splashModuleHandle(), 0)
	if hwnd == 0 {
		LogfUI("splash: window create failed")
		return
	}
	splashHwnd = hwnd

	// 【ULW 专用分层态】此窗口只能用 UpdateLayeredWindow 呈现（per-pixel alpha）。
	// 绝不能先调 SetLayeredWindowAttributes——同一分层窗口两种机制互斥：
	// SLWA 一经调用，后续 ULW 全部静默失败（实测动画内容全消失，窗口只剩
	// WM_PAINT 的桌面快照）。首次 ULW 在 ShowWindow 后毫秒级跟上，无裸窗期。

	// DIB（渲染画布）
	hdr := bmpInfoSplash{}
	hdr.Header.Size = int32(unsafe.Sizeof(hdr.Header))
	hdr.Header.Width = int32(pw)
	hdr.Header.Height = -int32(ph) // top-down
	hdr.Header.Planes = 1
	hdr.Header.BitCount = 32
	hdr.Header.Compression = 0
	hdcScreen, _, _ := procGetDCS.Call(0)
	if hdcScreen == 0 {
		return
	}
	defer procReleaseDCS.Call(0, hdcScreen)
	memDC, _, _ := procCreateCompatDCS.Call(hdcScreen)
	if memDC == 0 {
		return
	}
	defer procDeleteDCS.Call(memDC)
	// vet-20261213: 同上——DIB 像素区地址全程以 unsafe.Pointer 持有：首帧 copy、渲染
	// 循环里 buf 每帧 clear + 叠加 + UpdateLayeredWindow 呈现都直接用该指针，不再以
	// uintptr 跨语句/跨循环存活后逐次转回指针。
	var bitsPtr unsafe.Pointer
	hbmp, _, _ := procCreateDIBSectionS.Call(memDC, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if hbmp == 0 || bitsPtr == nil {
		return
	}
	oldBmp, _, _ := procSelectObjectS.Call(memDC, hbmp)
	defer func() {
		procSelectObjectS.Call(memDC, oldBmp)
		procDeleteObjectS.Call(hbmp)
	}()

	// 首帧：BitBlt 实时桌面 → 画布（启动瞬间桌面原样，含其他窗口）
	procBitBltSpl.Call(memDC, 0, 0, uintptr(int32(pw)), uintptr(int32(ph)), hdcScreen, uintptr(int32(bx)), uintptr(int32(by)), 0x00CC0020 /*SRCCOPY*/)

	procShowWindowS.Call(hwnd, swShowNA)
	frameMu.Lock()
	frameBits = make([]byte, pw*ph*4)
	copy(frameBits, (*[1 << 28]byte)(bitsPtr)[:pw*ph*4])
	frameW, frameH = int32(pw), int32(ph)
	frameMu.Unlock()
	LogfUI("splash: window shown %dx%d at (%d,%d) (GDI mode, memory position)", pw, ph, bx, by)

	buf := (*[1 << 28]byte)(bitsPtr)
	start := time.Now()
	var m msgSplash
	for {
		select {
		case <-splashCancel:
			procShowWindowS.Call(hwnd, 0)
			LogfUI("splash: hidden (instant), destroying")
			time.Sleep(150 * time.Millisecond)
			procDestroyWindowS.Call(hwnd)
			return
		default:
		}
		el := time.Since(start).Seconds()
		if el > splashMaxLife.Seconds() {
			procShowWindowS.Call(hwnd, 0)
			procDestroyWindowS.Call(hwnd)
			return
		}
		// ULW 帧：清零画布（真透明底）→ LOGO/进度条绘制（blend 到零底自动预乘）
		// → UpdateLayeredWindow 呈现 premultiplied 内容（真透明：alpha=0
		// 区域 RGB=0 全透明，壁纸/窗口完整透过；LOGO/进度条不透明浮现）。
		// 【大黑框根除】绝不整幅填充实底色——不透明底就是用户看到的"大黑框"。
		clear((*[1 << 28]byte)(bitsPtr)[:pw*ph*4])
		renderSplashFrameOnDesktop(el, buf, pw, ph)
		ptDst := pointSplash{X: int32(bx), Y: int32(by)}
		szDst := sizeSplash{X: int32(pw), Y: int32(ph)}
		ptSrc := pointSplash{X: 0, Y: 0}
		blend := blendFuncSplash{BlendOp: 0 /*AC_SRC_OVER*/, SrcConstantAlpha: 255, AlphaFormat: 1 /*AC_SRC_ALPHA*/}
		procUpdateLayeredW.Call(
			hwnd,
			0, /*hdcDst=NULL*/
			uintptr(unsafe.Pointer(&ptDst)),
			uintptr(unsafe.Pointer(&szDst)),
			memDC,
			uintptr(unsafe.Pointer(&ptSrc)),
			0, /*crKey*/
			uintptr(unsafe.Pointer(&blend)),
			2, /*ULW_ALPHA*/
		)
		for {
			r1, _, _ := procPeekMessageSpl.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0x0001)
			if r1 == 0 {
				break
			}
			procTranslateMsgSpl.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMsgSpl.Call(uintptr(unsafe.Pointer(&m)))
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// renderSplashFrameOnDesktop draws static desktop bg + logo + progress bar.
// renderSplashFrameOnDesktop 在实时桌面上绘制：闪电 logo（中心上方）+
// 紫色加载进度条（循环填充，加载完成率样式）。CPU 混合，opaque 输出。
func renderSplashFrameOnDesktop(t float64, buf *[1 << 28]byte, w, h int) {
	cx := float64(w) / 2
	cy := float64(h) / 2

	// （画布已由调用方清零=真透明底；LOGO/进度条像素覆盖其上，blend 到零底自动预乘）
	// ---- 进度条几何 ----
	const barW, barH, barR = 360, 10, 5
	bx := cx - barW/2
	by := cy - barH/2 + 46 // 条在中心下方 46px（logo 在上方）
	// 单次填充：2.7s 从 0 跑到 100%（与 ui-ready reveal 时刻匹配——刚好
	// 跑完 UI 进入）；跑满后保持 100% 等待揭示。
	const progressDur = 3.7 // 秒（用户调优：加快 1 秒）
	p := t / progressDur
	if p > 1 {
		p = 1
	}
	fill := splashEase(p) // ease-in-out 填充
	fillW := barW * fill

	// blendRectInto：把 (r,g,b,a) 颜色按圆角矩形区域混合进画布
	blendRectInto := func(rxf, ryf, rwf, rhf, rr int, r, g, b, a float64) {
		rx, ry, rw, rh := float64(rxf), float64(ryf), float64(rwf), float64(rhf)
		y0 := int(ry)
		if y0 < 0 {
			y0 = 0
		}
		y1 := int(ry + rh)
		if y1 > h {
			y1 = h
		}
		x0 := int(rx)
		if x0 < 0 {
			x0 = 0
		}
		x1 := int(rx + float64(rw))
		if x1 > w {
			x1 = w
		}
		fr := float64(rr)
		for y := y0; y < y1; y++ {
			row := y * w
			for x := x0; x < x1; x++ {
				// 圆角判定：四角区域点到圆心距离 > rr 则跳过
				cnr := false
				l, t, rgt, btm := rx, ry, rx+rw, ry+rh
				switch {
				case x < int(l)+rr && y < int(t)+rr:
					dx, dy := float64(x)-l-float64(rr), float64(y)-t-float64(rr)
					cnr = dx*dx+dy*dy > fr*fr
				case x >= int(rgt)-rr && y < int(t)+rr:
					dx, dy := float64(x)-rgt+float64(rr), float64(y)-t-float64(rr)
					cnr = dx*dx+dy*dy > fr*fr
				case x < int(l)+rr && y >= int(btm)-rr:
					dx, dy := float64(x)-l-float64(rr), float64(y)-btm+float64(rr)
					cnr = dx*dx+dy*dy > fr*fr
				case x >= int(rgt)-rr && y >= int(btm)-rr:
					dx, dy := float64(x)-rgt+float64(rr), float64(y)-btm+float64(rr)
					cnr = dx*dx+dy*dy > fr*fr
				}
				if cnr {
					continue
				}
				i := (row + x) * 4
				bb := float64(buf[i+0]) / 255
				bg := float64(buf[i+1]) / 255
				br := float64(buf[i+2]) / 255
				outr := a*(r/255) + (1-a)*br
				outg := a*(g/255) + (1-a)*bg
				outb := a*(b/255) + (1-a)*bb
				buf[i+0] = byte(outb * 255)
				buf[i+1] = byte(outg * 255)
				buf[i+2] = byte(outr * 255)
				buf[i+3] = 0xFF
			}
		}
	}

	// 槽底：深色半透明（任何壁纸上都可见）
	blendRectInto(int(bx-2), int(by-2), barW+4, barH+4, barR+2, 10, 10, 14, 0.45)
	// 紫色填充（加载完成率）
	if fillW >= 2 {
		blendRectInto(int(bx), int(by), int(fillW), barH, barR, 139, 92, 246, 0.95)
	}

	// ---- 品牌 LOGO（官网 icon.png 位图，紫色调映射，条上方居中）----
	loadLogo()
	if len(logoRGBA) == int(logoW*logoH)*4 {
		lw, lh := int(logoW), int(logoH)
		lx := int(cx) - lw/2
		ly := int(cy) - lh/2 - 46
		for ly0 := 0; ly0 < lh; ly0++ {
			dy := ly + ly0
			if dy < 0 || dy >= h {
				continue
			}
			row := dy * w
			for lx0 := 0; lx0 < lw; lx0++ {
				dx := lx + lx0
				if dx < 0 || dx >= w {
					continue
				}
				o := (ly0*lw + lx0) * 4
				sa := float64(logoRGBA[o+3]) / 255
				if sa <= 0.01 {
					continue
				}
				i := (row + dx) * 4
				bb := float64(buf[i+0]) / 255
				bg := float64(buf[i+1]) / 255
				br := float64(buf[i+2]) / 255
				sr := float64(logoRGBA[o+0]) / 255
				sg := float64(logoRGBA[o+1]) / 255
				sb := float64(logoRGBA[o+2]) / 255
				outr := sa*sr + (1-sa)*br
				outg := sa*sg + (1-sa)*bg
				outb := sa*sb + (1-sa)*bb
				buf[i+0] = byte(outb * 255)
				buf[i+1] = byte(outg * 255)
				buf[i+2] = byte(outr * 255)
				buf[i+3] = 0xFF
			}
		}
	}
}

var splashLogoPts = [7][2]float64{
	{12, 2}, {5.5, 13}, {10, 13}, {9, 22}, {17.5, 10}, {12.5, 10}, {12, 2},
}

func splashEase(p float64) float64 {
	if p < 0.5 {
		return 2 * p * p
	}
	return 1 - 2*(1-p)*(1-p)
}

// splashPolyDist 点到闪电折线各段的最小距离（svg 坐标系）
func splashPolyDist(px, py float64) float64 {
	min := 1e9
	n := len(splashLogoPts)
	for i := 0; i < n-1; i++ {
		x1, y1 := splashLogoPts[i][0], splashLogoPts[i][1]
		x2, y2 := splashLogoPts[i+1][0], splashLogoPts[i+1][1]
		ex, ey := x2-x1, y2-y1
		l2 := ex*ex + ey*ey
		if l2 == 0 {
			continue
		}
		tt := ((px-x1)*ex + (py-y1)*ey) / l2
		if tt < 0 {
			tt = 0
		}
		if tt > 1 {
			tt = 1
		}
		cx := x1 + tt*ex
		cy := y1 + tt*ey
		ddx, ddy := px-cx, py-cy
		d := math.Sqrt(ddx*ddx + ddy*ddy)
		if d < min {
			min = d
		}
	}
	return min
}

















