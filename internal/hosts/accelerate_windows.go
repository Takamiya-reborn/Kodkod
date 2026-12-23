package hosts

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// 接管块持久化: 与CA证书同等策略——写入后落盘保留, 不随程序退出清理,
// 启动时块内容一致则免提权重写(免UAC); 仅提供手动清理入口

// RunChild 接管子进程主流程
// 写hosts→刷新DNS缓存→退出(块持久保留, 下次启动IsApplied命中免UAC)
func RunChild(domains []string) error {
	if err := Apply(domains); err != nil {
		return fmt.Errorf("write hosts block: %w", err)
	}
	FlushDns()
	return nil
}

// RunRemoveChild 清理子进程主流程
// 清除接管块→刷新DNS缓存(手动清理入口, 提权执行)
func RunRemoveChild() error {
	if err := Remove(); err != nil {
		return fmt.Errorf("remove hosts block: %w", err)
	}
	FlushDns()
	return nil
}

// ElevateAccelerate 通过UAC提权拉起接管子进程
// 子进程窗口隐藏(SW_HIDE), 与install-cert同一套提权方式
func ElevateAccelerate(domains []string) error {
	args := "hosts-accelerate"
	for _, domain := range domains {
		args += " " + domain
	}
	return shellExecuteRunas(args)
}

// ElevateRemove 通过UAC提权拉起清理子进程(手动清理入口)
func ElevateRemove() error {
	return shellExecuteRunas("hosts-remove")
}

// shellExecuteRunas 以管理员身份运行自身并携带参数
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
		0, // SW_HIDE: 子进程无任何可见窗口
	)
	if result <= 32 {
		return fmt.Errorf("ShellExecuteW failed with code %d (UAC被拒绝?)", result)
	}
	return nil
}

// FlushDns 刷新系统DNS缓存, 让hosts变更仅需刷新一次
func FlushDns() {
	exec.Command("ipconfig", "/flushdns").Run()
}
