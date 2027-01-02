package ui

import (
	"context"
	"embed"
	"fmt"
	goruntime "runtime"
	"syscall"
	"unsafe"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// 原生托盘: Shell_NotifyIconW + 手写消息循环, 与sysnet.WatchSessionEnd同模式.
// Win32窗口消息线程亲和: 托盘goroutine必须LockOSThread, 建窗与GetMessage
// 泵循环钉在同一OS线程(energye/systray未锁独立goroutine, 调度迁走后
// GetMessage泵不到托盘窗口队列, 托盘点击全部无反应, 见2027-01卡死事故).

// 托盘消息常量
const (
	wmTrayCallback  = 0x8000 + 1 // WM_APP+1, Shell_NotifyIcon回调
	wmLbuttonUp     = 0x0202
	wmLbuttonDblClk = 0x0203
	wmRbuttonUp     = 0x0205
	wmClose         = 0x0010
	wmDestroy       = 0x0002
	menuShowID      = 1001
	menuQuitID      = 1002
	nimAdd          = 0
	nimDelete       = 2
	nifMessage      = 0x1
	nifIcon         = 0x2
	nifTip          = 0x4
	tpmLeftAlign    = 0x0000
	tpmBottomAlign  = 0x0020
	tpmReturnCmd    = 0x0100
	idcArrow        = 32512
	smCxSmIcon      = 49 // SM_CXSMICON: 托盘小图标逻辑尺寸(DPI感知进程下已含缩放)
)

// user32/shell32过程
var (
	trayUser32              = syscall.NewLazyDLL("user32.dll")
	procRegisterClassExW    = trayUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = trayUser32.NewProc("CreateWindowExW")
	procGetMessageW         = trayUser32.NewProc("GetMessageW")
	procTranslateMessage    = trayUser32.NewProc("TranslateMessage")
	procDispatchMessageW    = trayUser32.NewProc("DispatchMessageW")
	procDefWindowProcW      = trayUser32.NewProc("DefWindowProcW")
	procDestroyWindow       = trayUser32.NewProc("DestroyWindow")
	procPostQuitMessage     = trayUser32.NewProc("PostQuitMessage")
	procPostMessageW        = trayUser32.NewProc("PostMessageW")
	procLoadCursorW         = trayUser32.NewProc("LoadCursorW")
	procGetCursorPos        = trayUser32.NewProc("GetCursorPos")
	procSetForegroundWindow = trayUser32.NewProc("SetForegroundWindow")
	procCreatePopupMenu     = trayUser32.NewProc("CreatePopupMenu")
	procAppendMenuW         = trayUser32.NewProc("AppendMenuW")
	procTrackPopupMenuEx    = trayUser32.NewProc("TrackPopupMenuEx")
	procIconFromResourceEx  = trayUser32.NewProc("CreateIconFromResourceEx")
	procGetSystemMetrics    = trayUser32.NewProc("GetSystemMetrics")
	procShellNotifyIconW    = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")
)

// 包级状态: 回调只建一次, ctx与句柄循环期间不变
var (
	trayCallback uintptr
	trayCtx      context.Context
	trayHwnd     uintptr
	trayMenu     uintptr
	trayIcon     syscall.Handle
	trayNid      notifyIconData
)

// notifyIconData NOTIFYICONDATAW结构(amd64布局, sizeof=976)
type notifyIconData struct {
	cbSize           uint32
	_                [4]byte
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	_                [4]byte
	hIcon            syscall.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     syscall.Handle
}

// trayMsg MSG结构
type trayMsg struct {
	hwnd    syscall.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// trayWndClassEx WNDCLASSEXW结构(amd64布局)
type trayWndClassEx struct {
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

// RunTray 启动托盘: 锁线程→建窗→挂托盘图标→消息循环, 退出时回调RequestQuit
func RunTray(ctx context.Context, iconFS embed.FS) error {
	// 托盘窗口与消息循环必须钉在同一OS线程, 前提条件, 见文件头注释
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	trayCtx = ctx

	icoData, err := readIcon(iconFS)
	if err != nil {
		return fmt.Errorf("read tray icon: %w", err)
	}
	trayIcon, err = iconFromICO(icoData)
	if err != nil {
		return fmt.Errorf("decode tray icon: %w", err)
	}

	if trayCallback == 0 {
		trayCallback = syscall.NewCallback(trayWndProc)
	}
	hwnd, err := createTrayWindow()
	if err != nil {
		return err
	}
	trayHwnd = hwnd

	if err := addTrayIcon(); err != nil {
		return err
	}
	// 消息循环: GetMessageW返回0(WM_QUIT)即退出
	var m trayMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			RequestQuit(ctx)
			return nil
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// createTrayWindow 注册窗口类并创建隐藏顶层窗口(非message-only, 托盘回调直达)
func createTrayWindow() (uintptr, error) {
	className, err := syscall.UTF16PtrFromString("KodkodTray")
	if err != nil {
		return 0, err
	}
	hInstance, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	if hInstance == 0 {
		return 0, fmt.Errorf("GetModuleHandleW failed")
	}
	cursor, _, _ := procLoadCursorW.Call(0, uintptr(idcArrow))
	wc := trayWndClassEx{
		cbSize:        uint32(unsafe.Sizeof(trayWndClassEx{})),
		lpfnWndProc:   trayCallback,
		hInstance:     syscall.Handle(hInstance),
		hIcon:         trayIcon,
		hCursor:       syscall.Handle(cursor),
		lpszClassName: className,
		hIconSm:       trayIcon,
	}
	atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return 0, fmt.Errorf("RegisterClassExW failed")
	}
	// style全0不含WS_VISIBLE: 常驻隐藏, 只作托盘消息宿主
	hwnd, _, callErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		0,
		0, 0, 0, 0, 0,
		0, 0,
		hInstance, 0,
	)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW failed: %v", callErr)
	}
	return hwnd, nil
}

// addTrayIcon 挂托盘图标(NIM_ADD): 回调消息+图标+tooltip
func addTrayIcon() error {
	tip, err := syscall.UTF16FromString("Kodkod")
	if err != nil {
		return err
	}
	trayNid = notifyIconData{
		cbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:             trayHwnd,
		uID:              1,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTrayCallback,
		hIcon:            trayIcon,
	}
	copy(trayNid.szTip[:], tip)
	res, _, callErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&trayNid)))
	if res == 0 {
		return fmt.Errorf("Shell_NotifyIconW(NIM_ADD) failed: %v", callErr)
	}
	return nil
}

// removeTrayIcon 摘除托盘图标(NIM_DELETE)
func removeTrayIcon() {
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&trayNid)))
}

// trayWndProc 托盘窗口过程: 回调消息分发+退出, 其余交系统默认
func trayWndProc(hwnd uintptr, msg uint32, wParam uintptr, lParam uintptr) uintptr {
	switch msg {
	case wmTrayCallback:
		// lParam低16位为鼠标消息
		switch lParam & 0xFFFF {
		case wmLbuttonUp, wmLbuttonDblClk:
			// wails WindowShow: PostMessage到主线程, 托盘线程调用安全
			wailsruntime.WindowShow(trayCtx)
		case wmRbuttonUp:
			showTrayMenu()
		}
		return 0
	case wmClose:
		// 退出菜单: 先摘图标再销毁, WM_DESTROY兜底
		removeTrayIcon()
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		removeTrayIcon()
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// showTrayMenu 右键弹菜单: SetForegroundWindow保证点外面能收起,
// TPM_RETURNCMD直接返回选中项, 免WM_COMMAND中转
func showTrayMenu() {
	if trayMenu == 0 {
		trayMenu = buildTrayMenu()
		if trayMenu == 0 {
			return
		}
	}
	var pt struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(trayHwnd)
	res, _, _ := procTrackPopupMenuEx.Call(
		trayMenu,
		uintptr(tpmReturnCmd|tpmBottomAlign|tpmLeftAlign),
		uintptr(pt.x), uintptr(pt.y),
		trayHwnd, 0,
	)
	// 消费遗留的WM_QUIT候选消息, 保证下次弹出正常(KB135788)
	procPostMessageW.Call(trayHwnd, 0, 0, 0)
	switch res {
	case menuShowID:
		wailsruntime.WindowShow(trayCtx)
	case menuQuitID:
		procPostMessageW.Call(trayHwnd, wmClose, 0, 0)
	}
}

// buildTrayMenu 创建右键菜单: 显示/退出
func buildTrayMenu() uintptr {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return 0
	}
	showText, err1 := syscall.UTF16PtrFromString("显示")
	quitText, err2 := syscall.UTF16PtrFromString("退出")
	if err1 != nil || err2 != nil {
		return 0
	}
	procAppendMenuW.Call(menu, 0, menuShowID, uintptr(unsafe.Pointer(showText)))
	procAppendMenuW.Call(menu, 0, menuQuitID, uintptr(unsafe.Pointer(quitText)))
	return menu
}

// iconFromICO 从嵌入的.ico字节解析图标项, CreateIconFromResourceEx转HICON.
// 按系统DPI需要的托盘小图标尺寸选图: 取不小于目标的最小项(缩小平滑),
// 没有更大的就用最大项放大; 固定用16x16原图在高分屏会被拉伸发糊
func iconFromICO(data []byte) (syscall.Handle, error) {
	// ICONDIR: reserved(2)+type(2)+count(2)
	if len(data) < 22 || data[2] != 1 || data[3] != 0 {
		return 0, fmt.Errorf("invalid ico file")
	}
	count := int(data[4]) | int(data[5])<<8
	if count < 1 {
		return 0, fmt.Errorf("empty ico file")
	}
	type entry struct{ width, bytesInRes, offset uint32 }
	entries := make([]entry, 0, count)
	for i := 0; i < count; i++ {
		e := data[6+i*16:]
		w := uint32(e[0])
		if w == 0 {
			w = 256 // width字节0表示256
		}
		res := uint32(e[8]) | uint32(e[9])<<8 | uint32(e[10])<<16 | uint32(e[11])<<24
		off := uint32(e[12]) | uint32(e[13])<<8 | uint32(e[14])<<16 | uint32(e[15])<<24
		if int(off)+int(res) > len(data) {
			continue
		}
		entries = append(entries, entry{w, res, off})
	}
	if len(entries) == 0 {
		return 0, fmt.Errorf("no usable ico entries")
	}
	target, _, _ := procGetSystemMetrics.Call(uintptr(smCxSmIcon))
	desired := int(target)
	if desired <= 0 {
		desired = 16
	}
	best := entries[0]
	for _, e := range entries {
		if e.width >= uint32(desired) && e.width < best.width {
			best = e // 不小于目标的最小项
		}
	}
	if best.width < uint32(desired) {
		for _, e := range entries {
			if e.width > best.width {
				best = e // 全部偏小则取最大项放大
			}
		}
	}
	hIcon, _, callErr := procIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&data[best.offset])),
		uintptr(best.bytesInRes),
		1, // fIcon
		0x00030000,
		uintptr(desired), uintptr(desired), // 按DPI目标尺寸重建
		0x00000000, // LR_DEFAULTCOLOR
	)
	if hIcon == 0 {
		return 0, fmt.Errorf("CreateIconFromResourceEx failed: %v", callErr)
	}
	return syscall.Handle(hIcon), nil
}

func readIcon(fsys embed.FS) ([]byte, error) {
	data, err := fsys.ReadFile("build/icon.ico")
	return data, err
}
