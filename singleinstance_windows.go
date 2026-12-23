//go:build windows

package main

import (
	"context"
	"syscall"

	"golang.org/x/sys/windows"
)

// 命名互斥量: Local\前缀限定当前会话, 防多用户场景误判
const singleInstanceMutex = `Local\Kodkod.SingleInstance`

// 唤起窗口的命名事件: 第二实例SetEvent, 首实例收到后显示主窗口
const showWindowEventName = `Local\Kodkod.ShowWindow`

// showWindowEvent 首实例持有的通知事件句柄
var showWindowEvent windows.Handle

// acquireSingleInstance 保证只有一个kodkod实例运行
// 双开会让第二个实例把第一个的系统代理当成"其他软件"(误报Clash冲突),
// 且任一实例退出都会Restore掉对方的代理设置
// 返回是否获得锁, 以及释放锁的函数
func acquireSingleInstance() (bool, func()) {
	name, err := syscall.UTF16PtrFromString(singleInstanceMutex)
	if err != nil {
		// 名字异常时不设防, 不阻断主流程
		return true, func() {}
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if err == nil {
		createShowWindowEvent()
		return true, func() { windows.CloseHandle(handle) }
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		return false, func() {}
	}
	// 其他创建失败同样不设防
	createShowWindowEvent()
	return true, func() {}
}

// createShowWindowEvent 首实例创建唤起事件, 失败只是失去"双击图标唤起窗口"能力, 不阻断主流程
func createShowWindowEvent() {
	name, err := syscall.UTF16PtrFromString(showWindowEventName)
	if err != nil {
		return
	}
	// 自动复位事件, 每次SetEvent唤醒一次等待循环
	if ev, err := windows.CreateEvent(nil, 0, 0, name); err == nil {
		showWindowEvent = ev
	}
}

// SignalShowWindow 已有实例在运行时由第二实例调用: 通知首实例显示主窗口
func SignalShowWindow() {
	name, err := syscall.UTF16PtrFromString(showWindowEventName)
	if err != nil {
		return
	}
	// EVENT_MODIFY_STATE: 仅需SetEvent权限
	ev, err := windows.OpenEvent(0x0002, false, name)
	if err != nil {
		// 首实例还没建好事件(刚启动)或已异常, 静默退出兜底
		return
	}
	defer windows.CloseHandle(ev)
	_ = windows.SetEvent(ev)
}

// AwaitShowRequests 首实例等待唤起请求, 每收到一次就把主窗口亮出来
// 轮询式等待以便响应ctx取消(进程退出时goroutine随进程终止, ctx只是礼貌收尾)
func AwaitShowRequests(ctx context.Context, onShow func()) {
	if showWindowEvent == 0 {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		state, err := windows.WaitForSingleObject(showWindowEvent, 500)
		if err != nil {
			return
		}
		// WAIT_OBJECT_0: 事件被触发, 显示窗口
		if state == 0 {
			onShow()
		}
	}
}
