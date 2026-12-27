package uu

import (
	"os"
	"strings"
	"unsafe"

	"github.com/Takamiya-reborn/kodkod/internal/hosts"
	"golang.org/x/sys/windows"
)

// UU加速器在场检测: 全程只读零残留, 供kodkod让位判断
// 判据(任一命中): UU进程族在运行(uu.exe与uu_前缀家族), hosts文件存在UU标记(#uu_acc, 含停用条目)
// 保守策略: 进程在哪怕没加速也让位, 从根上消灭双方同时写hosts的竞态窗口

// uuHostsMarker hosts条目里UU的标记(活动条目尾部与停用条目注释都带)
const uuHostsMarker = "#uu_acc"

// Detected UU加速器是否在场
func Detected() bool {
	return Running() || Marked()
}

// isUUProcessName 进程名是否属于UU家族(纯函数供测试)
func isUUProcessName(name string) bool {
	lower := strings.ToLower(name)
	return lower == "uu.exe" || strings.HasPrefix(lower, "uu_")
}

// Running UU进程族是否有存活(进程快照枚举, 无权限要求)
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
		if isUUProcessName(windows.UTF16ToString(entry.ExeFile[:])) {
			return true
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			return false
		}
	}
}

// Marked hosts文件是否含UU标记
func Marked() bool {
	data, err := os.ReadFile(hosts.Path())
	if err != nil {
		return false
	}
	return markedIn(string(data))
}

// markedIn hosts内容是否含UU标记(纯函数供测试)
func markedIn(content string) bool {
	return strings.Contains(content, uuHostsMarker)
}
