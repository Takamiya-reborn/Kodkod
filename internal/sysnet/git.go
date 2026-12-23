package sysnet

import (
	"fmt"
	"os/exec"
	"syscall"
)

// SetGitProxy git代理
func SetGitProxy(port int) {
	set("http.https://github.com/.proxy", addr(port))
}

// RestoreGitProxy 清除git代理
func RestoreGitProxy() {
	unset("http.https://github.com/.proxy")
}

// set 执行 git config 设置
func set(key string, value string) {
	newCmd("git", "config", "--global", key, value).Run()
}

// unset 执行 git config 移除
func unset(key string) {
	newCmd("git", "config", "--global", "--unset", key).Run()
}

// newCmd 构造无控制台的子进程命令
// GUI进程(-H windowsgui)启动git等控制台程序时,Windows会为其分配可见控制台,
// 造成启动/退出闪出命令行窗口;CREATE_NO_WINDOW禁止分配,全程零可见窗口
func newCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	return cmd
}

// addr 代理地址
func addr(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}
