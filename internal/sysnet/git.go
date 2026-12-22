package sysnet

import (
	"fmt"
	"os/exec"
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
	exec.Command("git", "config", "--global", key, value).Run()
}

// unset 执行 git config 移除
func unset(key string) {
	exec.Command("git", "config", "--global", "--unset", key).Run()
}

// addr 代理地址
func addr(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}
