package hosts

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// 接管块持久化: 落盘保留, 启动一致免提权, 仅手动清理

// RunChild 接管子进程: 写hosts+刷新DNS
func RunChild(domains []string) error {
	if err := Apply(domains); err != nil {
		return fmt.Errorf("write hosts block: %w", err)
	}
	FlushDns()
	return nil
}

// RunRemoveChild 清理子进程: 清块+刷新DNS
func RunRemoveChild() error {
	if err := Remove(); err != nil {
		return fmt.Errorf("remove hosts block: %w", err)
	}
	FlushDns()
	return nil
}

// ElevateAccelerate UAC提权拉起接管子进程
func ElevateAccelerate(domains []string) error {
	args := "hosts-accelerate"
	for _, domain := range domains {
		args += " " + domain
	}
	return shellExecuteRunas(args)
}

// ElevateRemove UAC提权清理子进程
func ElevateRemove() error {
	return shellExecuteRunas("hosts-remove")
}

// shellExecuteRunas 管理员运行自身
func shellExecuteRunas(args string) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find executable: %w", err)
	}
	verb, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return fmt.Errorf("prepare elevation request: %w", err)
	}
	exe, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return fmt.Errorf("prepare executable path: %w", err)
	}
	argPtr, err := syscall.UTF16PtrFromString(args)
	if err != nil {
		return fmt.Errorf("prepare arguments: %w", err)
	}
	var shell32 = syscall.NewLazyDLL("shell32.dll")
	var procShellExecute = shell32.NewProc("ShellExecuteW")
	result, _, _ := procShellExecute.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(exe)),
		uintptr(unsafe.Pointer(argPtr)),
		0,
		0, // SW_HIDE
	)
	if result <= 32 {
		return fmt.Errorf("ShellExecuteW failed with code %d (UAC被拒绝?)", result)
	}
	return nil
}

// FlushDns 刷新DNS缓存
func FlushDns() {
	exec.Command("ipconfig", "/flushdns").Run()
}
