//go:build windows

package singleinstance

import (
	"context"
	"syscall"

	"golang.org/x/sys/windows"
)

// 命名互斥量, Local限定会话
const singleInstanceMutex = `Local\Kodkod.SingleInstance`

// 唤起事件: 二实例SetEvent唤醒首实例
const showWindowEventName = `Local\Kodkod.ShowWindow`

// showWindowEvent 首实例事件句柄
var showWindowEvent windows.Handle

// Acquire 单实例锁, 防双开代理互扰
func Acquire() (bool, func()) {
	name, err := syscall.UTF16PtrFromString(singleInstanceMutex)
	if err != nil {
		// 名字异常不设防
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
	// 创建失败不设防
	createShowWindowEvent()
	return true, func() {}
}

// createShowWindowEvent 创建唤起事件, 失败不阻断
func createShowWindowEvent() {
	name, err := syscall.UTF16PtrFromString(showWindowEventName)
	if err != nil {
		return
	}
	// 自动复位事件
	if ev, err := windows.CreateEvent(nil, 0, 0, name); err == nil {
		showWindowEvent = ev
	}
}

// SignalShowWindow 二实例通知首实例显示窗口
func SignalShowWindow() {
	name, err := syscall.UTF16PtrFromString(showWindowEventName)
	if err != nil {
		return
	}
	// EVENT_MODIFY_STATE: SetEvent所需权限
	ev, err := windows.OpenEvent(0x0002, false, name)
	if err != nil {
		// 首实例未就绪, 静默退出
		return
	}
	defer windows.CloseHandle(ev)
	_ = windows.SetEvent(ev)
}

// AwaitShowRequests 首实例等待唤起请求, 轮询响应ctx取消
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
		// WAIT_OBJECT_0: 事件触发
		if state == 0 {
			onShow()
		}
	}
}
