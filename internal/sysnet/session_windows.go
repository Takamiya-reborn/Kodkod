package sysnet

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// WM消息常量: 关机/注销广播
const (
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
)

// user32过程
var (
	user32               = syscall.NewLazyDLL("user32.dll")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
)

// 包级回调与清理函数: NewCallback只建一次, 重复注册会失败
var (
	sessionEndFn    func()
	sessionCallback uintptr
)

// WatchSessionEnd 监听关机/注销广播, 正常关机时在宽限窗口内同步执行清理.
// 用隐藏顶层窗口接收WM_QUERYENDSESSION/WM_ENDSESSION(message-only窗口收不到广播),
// 等价于UU服务PRESHUTDOWN的效果, 但零服务零驱动
func WatchSessionEnd(onEnd func()) {
	sessionEndFn = onEnd
	if sessionCallback == 0 {
		sessionCallback = syscall.NewCallback(sessionWndProc)
	}
	className, nameErr := syscall.UTF16PtrFromString("KodkodSessionWatch")
	if nameErr != nil {
		return
	}
	hInstance, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	if hInstance == 0 {
		return
	}

	// 注册窗口类
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   sessionCallback,
		hInstance:     syscall.Handle(hInstance),
		lpszClassName: className,
	}
	atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		// 注册失败则放弃, 清理还有守护+启动自愈+uninstall三层兜底
		return
	}

	// 隐藏顶层窗口: style全0不含WS_VISIBLE, parent=0非message-only
	title, _ := syscall.UTF16PtrFromString("kodkod-session-watch")
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0,
		0, 0,
		hInstance, 0,
	)
	if hwnd == 0 {
		return
	}

	// 消息循环: GetMessageW返回0(WM_QUIT)或-1(错误)时退出
	var m sessionMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// sessionWndProc 窗口过程: 关机/注销广播处理, 其余交系统默认
func sessionWndProc(hwnd uintptr, msg uint32, wParam uintptr, lParam uintptr) uintptr {
	switch msg {
	case wmQueryEndSession:
		// 同意结束会话, 换取宽限窗口
		return 1
	case wmEndSession:
		if wParam != 0 {
			runSessionEndCleanup()
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// runSessionEndCleanup 关机清理入口: recover防panic卡关机流程
func runSessionEndCleanup() {
	defer func() {
		if rec := recover(); rec != nil {
			fmt.Fprintf(os.Stderr, "session-end cleanup panicked: %v\n", rec)
		}
	}()
	if sessionEndFn != nil {
		sessionEndFn()
	}
}

// wndClassEx WNDCLASSEXW结构(amd64布局)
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

// sessionMsg MSG结构
type sessionMsg struct {
	hwnd    syscall.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}
