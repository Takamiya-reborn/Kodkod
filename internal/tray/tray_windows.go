//go:build windows

// Package tray 用纯 syscall 实现系统托盘图标与菜单。
package tray

import (
	"encoding/binary"
)
import (
	"embed"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

//go:embed icon.ico
var iconFS embed.FS

var iconData = func() []byte {
	b, err := iconFS.ReadFile("icon.ico")
	if err != nil {
		return nil
	}
	return b
}()

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	user32           = syscall.NewLazyDLL("user32.dll")
	shell32          = syscall.NewLazyDLL("shell32.dll")
	procRegisterCls  = user32.NewProc("RegisterClassExW")
	procCreateWnd    = user32.NewProc("CreateWindowExW")
	procDefWndProc   = user32.NewProc("DefWindowProcW")
	procGetMessage   = user32.NewProc("GetMessageW")
	procDispatchMsg  = user32.NewProc("DispatchMessageW")
	procPostQuit     = user32.NewProc("PostQuitMessage")
	procLoadIcon     = user32.NewProc("LoadIconW")
	procCreateMenu   = user32.NewProc("CreatePopupMenu")
	procAppendMenu   = user32.NewProc("AppendMenuW")
	procTrackMenu    = user32.NewProc("TrackPopupMenuEx")
	procDestroyMenu  = user32.NewProc("DestroyMenu")
	procSetFGWindow  = user32.NewProc("SetForegroundWindow")
	procShowWindow   = user32.NewProc("ShowWindow")
	procShellNotify  = shell32.NewProc("Shell_NotifyIconW")
	procGetModHandle = kernel32.NewProc("GetModuleHandleW")
	procGetCursorPos = user32.NewProc("GetCursorPos")
	procFindWindow   = user32.NewProc("FindWindowW")
	procSendMessage  = user32.NewProc("SendMessageW")
	procSleep        = kernel32.NewProc("Sleep")
	procGetThreadID  = kernel32.NewProc("GetCurrentThreadId")
	procPostThreadMsg = user32.NewProc("PostThreadMessageW")
)

const (
	wmAppTray = 0x8000 + 2 // WM_APP+2: 托盘回调消息
	nimAdd    = 0
	nimDel    = 2
	nifMsg    = 1
	nifIco    = 2
	nifTip    = 4
	mfString  = 0x0000
	mfSep     = 0x0800
	tpmRight  = 0x0002
	tpmReturn = 0x0100
	idIconApp = 32512
)

// 菜单命令 ID
const (
	mShow   = 3001
	mToggle = 3002
	mRefr   = 3003
	mQuit   = 3004
)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     syscall.Handle
	hIcon         syscall.Handle
	hCursor       syscall.Handle
	hbrBackground syscall.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       syscall.Handle
}

type msg struct {
	hwnd    syscall.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             syscall.Handle
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            syscall.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uTimeout         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     syscall.Handle
}

// Opts 是托盘的回调与状态。
type Opts struct {
	OnShow   func()      // 左键点击 / 菜单「显示主窗口」
	OnToggle func()      // 菜单「加速 开/关」
	OnRefr   func()      // 菜单「重新测速」
	OnQuit   func()      // 菜单「退出」
	IsOn     func() bool // 加速开关当前状态（菜单文字用）
}

var (
	hwnd      syscall.Handle
	uid       uint32 = 1
	opts      Opts
	mu        sync.Mutex
	running   bool
	threadID  uint32
)

// Run 启动托盘（在独立协程里调用，内部锁定 OS 线程跑消息循环）。
func Run(o Opts) {
	mu.Lock()
	if running {
		mu.Unlock()
		return
	}
	running = true
	opts = o
	mu.Unlock()

	runtime.LockOSThread()
	tid, _, _ := procGetThreadID.Call()
	mu.Lock()
	threadID = uint32(tid)
	mu.Unlock()

	hInst, _, _ := procGetModHandle.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("kodkodTray")
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     syscall.Handle(hInst),
		hIcon:         syscall.Handle(iconPtr()),
		lpszClassName: clsName,
	}
	procRegisterCls.Call(uintptr(unsafe.Pointer(&wc)))
	// message-only 窗口：不显示，只收托盘回调消息
	namePtr, _ := syscall.UTF16PtrFromString("")
	h, _, _ := procCreateWnd.Call(
		0, uintptr(unsafe.Pointer(clsName)), uintptr(unsafe.Pointer(namePtr)),
		0, 0, 0, 0, 0, 0, 0, hInst, 0)
	hwnd = syscall.Handle(h)
	addIcon()

	var m msg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 {
			break
		}
		procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
	removeIcon()
	mu.Lock()
	running = false
	mu.Unlock()
}

// Stop 停止托盘并删除图标。
// PostQuitMessage 只对当前线程生效，这里用 PostThreadMessageW
// 把 WM_QUIT 投递到托盘线程，让消息循环退出后删除图标。
func Stop() {
	mu.Lock()
	tid, ok := threadID, running && hwnd != 0
	mu.Unlock()
	if !ok {
		return
	}
	procPostThreadMsg.Call(uintptr(tid), 0x0012 /*WM_QUIT*/, 0, 0)
}

func iconPtr() uintptr {
	if h := iconEntryPx(256); h != 0 {
		return h
	}
	h, _, _ := procLoadIcon.Call(0, uintptr(idIconApp))
	return h
}

// iconEntryPx 从内嵌 icon.ico 里取最接近目标尺寸的条目，
// 用 CreateIconFromResourceEx 在内存中创建 HICON（不落盘）。
func iconEntryPx(target int) uintptr {
	proc := user32.NewProc("CreateIconFromResourceEx")
	if len(iconData) < 6 {
		return 0
	}
	n := int(binary.LittleEndian.Uint16(iconData[4:6]))
	best, bestDiff, bestW, bestH := 0, 1<<30, 0, 0
	for i := 0; i < n && 6+16*(i+1) <= len(iconData); i++ {
		e := iconData[6+16*i : 6+16*(i+1)]
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if abs(w-target) < bestDiff {
			bestDiff = abs(w - target)
			bestW, bestH = w, h
			best = int(binary.LittleEndian.Uint32(e[12:16]))
		}
	}
	if best <= 0 || best > len(iconData) {
		return 0
	}
	payload := iconData[best:]
	h, _, _ := proc.Call(
		uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)),
		1, 0x00030000, uintptr(bestW), uintptr(bestH), 0x80 /*LR_DEFAULTCOLOR*/)
	return h
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// SetWindowIcon 按标题查找主窗口，把标题栏大/小图标设为 logo。
// go build 构建时窗口类不会自动使用 exe 资源图标，需主动设置。
// 在窗口创建后调用；找不到时自动重试（约 10 秒）。
func SetWindowIcon(title string) {
	tp, _ := syscall.UTF16PtrFromString(title)
	var hwndFound uintptr
	for i := 0; i < 40; i++ {
		h, _, _ := procFindWindow.Call(0, uintptr(unsafe.Pointer(tp)))
		if h != 0 {
			hwndFound = h
			break
		}
		procSleep.Call(250)
	}
	if hwndFound == 0 {
		return
	}
	if big := iconEntryPx(256); big != 0 {
		procSendMessage.Call(hwndFound, 0x0080 /*WM_SETICON*/, 1 /*ICON_BIG*/, big)
	}
	if small := iconEntryPx(32); small != 0 {
		procSendMessage.Call(hwndFound, 0x0080, 0 /*ICON_SMALL*/, small)
	}
}

func addIcon() {
	tip, _ := syscall.UTF16FromString("Kodkod")
	var ni notifyIconData
	ni.cbSize = uint32(unsafe.Sizeof(ni))
	ni.hWnd = hwnd
	ni.uID = uid
	ni.uFlags = nifMsg | nifIco | nifTip
	ni.uCallbackMessage = wmAppTray
	ni.hIcon = syscall.Handle(iconPtr())
	copy(ni.szTip[:], tip)
	procShellNotify.Call(uintptr(nimAdd), uintptr(unsafe.Pointer(&ni)))
}

func removeIcon() {
	var ni notifyIconData
	ni.cbSize = uint32(unsafe.Sizeof(ni))
	ni.hWnd = hwnd
	ni.uID = uid
	procShellNotify.Call(uintptr(nimDel), uintptr(unsafe.Pointer(&ni)))
}

func wndProc(h syscall.Handle, m uint32, wp, lp uintptr) uintptr {
	if h == hwnd && m == wmAppTray {
		switch lp & 0xFFFF {
		case 0x0202: // WM_LBUTTONUP: 左键单击显示主窗口
			if opts.OnShow != nil {
				opts.OnShow()
			}
		case 0x0205: // WM_RBUTTONUP: 右键弹菜单
			showMenu()
		}
		return 0
	}
	if m == 0x0010 { // WM_CLOSE
		procPostQuit.Call(0)
		return 0
	}
	r, _, _ := procDefWndProc.Call(uintptr(h), uintptr(m), wp, lp)
	return r
}

func showMenu() {
	menu, _, _ := procCreateMenu.Call()
	defer procDestroyMenu.Call(menu)
	appendItem(menu, mShow, "显示主窗口")
	on := "加速：关"
	if opts.IsOn != nil && opts.IsOn() {
		on = "加速：开"
	}
	appendItem(menu, mToggle, on)
	appendItem(menu, mRefr, "重新测速")
	appendSep(menu)
	appendItem(menu, mQuit, "退出")
	procSetFGWindow.Call(uintptr(hwnd))
	var pt struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// TPM_RETURNCMD：返回值即所选菜单项 ID
	cmd, _, _ := procTrackMenu.Call(menu, uintptr(tpmRight|tpmReturn),
		uintptr(pt.x), uintptr(pt.y), uintptr(hwnd), 0)
	switch cmd {
	case mShow:
		opts.OnShow()
	case mToggle:
		opts.OnToggle()
	case mRefr:
		opts.OnRefr()
	case mQuit:
		opts.OnQuit()
	}
}

func appendItem(menu, id uintptr, text string) {
	p, _ := syscall.UTF16PtrFromString(text)
	procAppendMenu.Call(menu, uintptr(mfString), id, uintptr(unsafe.Pointer(p)))
}

func appendSep(menu uintptr) {
	procAppendMenu.Call(menu, uintptr(mfSep), 0, 0)
}
