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

func set(key string, value string) {
	newCmd("git", "config", "--global", key, value).Run()
}

func unset(key string) {
	newCmd("git", "config", "--global", "--unset", key).Run()
}

// newCmd 无控制台子进程, CREATE_NO_WINDOW防闪命令行
func newCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	return cmd
}

func addr(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}
