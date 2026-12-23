package cert

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var shell32 = syscall.NewLazyDLL("shell32.dll")
var procShellExecute = shell32.NewProc("ShellExecuteW")

// ElevateInstallCert 通过UAC弹窗安装CA证书
// exe自身以runas提权执行install-cert子命令,子进程窗口隐藏(SW_HIDE),
// 避免提权时闪出命令行/主窗口打断无感体验
func ElevateInstallCert() error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find executable for CA installer: %w", err)
	}
	verb, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return fmt.Errorf("prepare elevation request: %w", err)
	}
	exe, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return fmt.Errorf("prepare executable path: %w", err)
	}
	args, err := syscall.UTF16PtrFromString("install-cert")
	if err != nil {
		return fmt.Errorf("prepare CA installer arguments: %w", err)
	}
	return shellExecuteRunas(verb, exe, args)
}

// ElevateRemoveCert 通过UAC弹窗提权卸载CA证书
// LocalMachine Root未提权删不掉, 由子进程uninstall-cert完成
func ElevateRemoveCert() error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find executable for CA uninstaller: %w", err)
	}
	verb, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return fmt.Errorf("prepare elevation request: %w", err)
	}
	exe, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return fmt.Errorf("prepare executable path: %w", err)
	}
	args, err := syscall.UTF16PtrFromString("uninstall-cert")
	if err != nil {
		return fmt.Errorf("prepare CA uninstaller arguments: %w", err)
	}
	return shellExecuteRunas(verb, exe, args)
}

// shellExecuteRunas 提权执行自身子命令(SW_HIDE)
func shellExecuteRunas(verb, exe, args *uint16) error {
	result, _, _ := procShellExecute.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(exe)),
		uintptr(unsafe.Pointer(args)),
		0,
		0, // SW_HIDE: 子进程无任何可见窗口
	)
	if result <= 32 {
		return fmt.Errorf("ShellExecuteW failed with code %d", result)
	}
	return nil
}
