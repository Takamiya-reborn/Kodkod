package uu

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// UU加速器在场检测: 全程只读零残留, 供kodkod让位判断
// 判据: UU加速进程在运行(主进程uu.exe与uu_家族, 排除常驻服务uu_service.exe)
// uu_service.exe是开机自启的Windows服务, 只要装着UU就常驻, 把它算在场会让kodkod永远让出hosts
// hosts标记(#uu_acc)不可作判据: UU退出后停用条目与残留活动条目永久留在hosts(实测),
// 按标记判定会永远误报在场; UU写hosts必在其主进程启动之后, 进程判据足以覆盖竞态窗口

// Detected UU加速器是否在场
func Detected() bool {
	return Running()
}

// isUUProcessName 进程名是否属于UU家族(纯函数供测试)
func isUUProcessName(name string) bool {
	lower := strings.ToLower(name)
	return lower == "uu.exe" || strings.HasPrefix(lower, "uu_")
}

// isResidentService 常驻后台服务进程名: 开机自启不代表正在加速, 不作为在场判据(纯函数供测试)
func isResidentService(name string) bool {
	return strings.ToLower(name) == "uu_service.exe"
}

// Running UU加速进程是否有存活(进程快照枚举, 无权限要求), 常驻服务不计数
func Running() bool {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return false
	}
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if isUUProcessName(name) && !isResidentService(name) {
			return true
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			return false
		}
	}
}

// Marked 已废弃: hosts标记会因UU残留条目永久误报, 在场判定只认进程, 见文件头注释
