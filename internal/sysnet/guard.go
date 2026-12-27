package sysnet

import (
	"strconv"

	"golang.org/x/sys/windows"
)

// 守护子进程兜底清理: 提权写hosts的子进程挂住等主进程退出,
// 主进程崩溃/被杀(Stop不执行)时由它以已有管理员权限清场, 全程零UAC

const kodkodKey = "Software\\Kodkod"
const guardPidName = "HostsGuardPid"
const cleanupEventName = "Local\\KodkodHostsGuardCleanup"
const syncEventName = "Local\\KodkodHostsSync"
const waitObject0 = 0x00000080 // WAIT_OBJECT_0

// cleanupSignal 主进程持有的清理信号句柄(包级单例, 单实例应用)
var cleanupSignal windows.Handle

const (
	procQueryLimited = 0x1000      // PROCESS_QUERY_LIMITED_INFORMATION
	procSynchronize  = 0x00100000  // SYNCHRONIZE
	waitInfinite     = 0xFFFFFFFF  // INFINITE
	stillActive      = 259         // STILL_ACTIVE
)

// RegisterGuard 记录守护子进程PID(HKCU, 提权子进程与主进程同用户)
func RegisterGuard(pid int) {
	setRegistryValue(kodkodKey, guardPidName, strconv.Itoa(pid))
}

// GuardPid 读取守护子进程PID, 无记录返回0
func GuardPid() int {
	pid, err := strconv.Atoi(getRegistryValue(kodkodKey, guardPidName))
	if err != nil {
		return 0
	}
	return pid
}

// ClearGuard 删除守护PID记录
func ClearGuard() {
	deleteRegistryValue(kodkodKey, guardPidName)
}

// GuardAlive 守护子进程是否存活
func GuardAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(procQueryLimited, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// InitCleanupSignal 主进程启动时创建清理信号(auto-reset命名内核事件)
// 必须先于守护子进程创建: 事件由主进程(中完整性)创建, 守护才能被授权SetEvent回写无碍
// 句柄不关闭, 内核对象随主进程退出自动消亡, 无系统残留
func InitCleanupSignal() {
	if cleanupSignal != 0 {
		return
	}
	name, err := windows.UTF16PtrFromString(cleanupEventName)
	if err != nil {
		return
	}
	if h, err := windows.CreateEvent(nil, 0, 0, name); err == nil {
		cleanupSignal = h
	}
}

// SignalCleanupSignal 通知守护子进程立即清场(不等主进程退出, 关机宽限窗口内也来得及)
func SignalCleanupSignal() bool {
	name, err := windows.UTF16PtrFromString(cleanupEventName)
	if err != nil {
		return false
	}
	h, err := windows.CreateEvent(nil, 0, 0, name) // 已存在则打开
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h) == nil
}

// SignalSyncSignal 通知守护子进程按UU在场状态同步hosts块(让位撤块/离场收回)
func SignalSyncSignal() bool {
	name, err := windows.UTF16PtrFromString(syncEventName)
	if err != nil {
		return false
	}
	h, err := windows.CreateEvent(nil, 0, 0, name) // 已存在则打开
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h) == nil
}

// WaitParentOrSignal 守护阻塞: 等主进程退出/清理信号/同步信号
// 清理信号触发时回调onSignal清场(须幂等), 清完继续等主进程退出后返回
// 同步信号触发时回调onSync按UU在场状态让位/收回hosts块(须幂等), 继续等待
func WaitParentOrSignal(parentPid int, onSignal func(), onSync func()) {
	ph, err := windows.OpenProcess(procSynchronize, false, uint32(parentPid))
	if err != nil {
		// 打不开主进程: 不守护不清理, 避免pid复用误判, 由下次启动自愈兜底
		return
	}
	defer windows.CloseHandle(ph)
	var eh windows.Handle
	if name, nerr := windows.UTF16PtrFromString(cleanupEventName); nerr == nil {
		if h, cerr := windows.CreateEvent(nil, 0, 0, name); cerr == nil { // 打开主进程创建的信号
			eh = h
			defer windows.CloseHandle(eh)
		}
	}
	var sh windows.Handle
	if name, nerr := windows.UTF16PtrFromString(syncEventName); nerr == nil {
		if h, cerr := windows.CreateEvent(nil, 0, 0, name); cerr == nil { // 打开或创建同步信号
			sh = h
			defer windows.CloseHandle(sh)
		}
	}
	for {
		handles := []windows.Handle{ph}
		if eh != 0 {
			handles = append(handles, eh)
		}
		if sh != 0 {
			handles = append(handles, sh)
		}
		v, err := windows.WaitForMultipleObjects(handles, false, waitInfinite)
		if err != nil {
			return
		}
		idx := int(v) - waitObject0
		if idx < 0 || idx >= len(handles) {
			return
		}
		if handles[idx] == ph {
			return // 主进程已退出
		}
		if handles[idx] == eh && onSignal != nil {
			onSignal()
		}
		if handles[idx] == sh && onSync != nil {
			onSync()
		}
	}
}

// NeedsProxyRestore 代理是否处于kodkod接管态(崩溃残留): 有保存原值或指向自身
func NeedsProxyRestore(selfAddr string) bool {
	if getRegistryValue(registryPath, savedServerKey) != "" {
		return true
	}
	return getRegistryValue(registryPath, "ProxyServer") == selfAddr
}
