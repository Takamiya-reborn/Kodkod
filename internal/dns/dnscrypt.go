package dns

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
)

// Manager dnscrypt-proxy 子进程管理
type Manager struct {
	exePath  string
	tomlPath string
	cmd      *exec.Cmd
}

// New 创建管理器
func New(binDir string) *Manager {
	exePath := filepath.Join(binDir, "dnscrypt-proxy.exe")
	tomlPath := filepath.Join(binDir, "dnscrypt-proxy.toml")
	return &Manager{exePath: exePath, tomlPath: tomlPath}
}

// Start 改写配置并启动子进程
func (m *Manager) Start(port int) (*net.UDPAddr, error) {
	if _, err := os.Stat(m.exePath); err != nil {
		return nil, err
	}
	if tomlContent, err := os.ReadFile(m.tomlPath); err == nil {
		newContent := rewriteToml(string(tomlContent), port)
		os.WriteFile(m.tomlPath, []byte(newContent), 0644)
	}
	cmd := exec.Command(m.exePath)
	cmd.Dir = filepath.Dir(m.tomlPath)
	cmd.Args = append(cmd.Args, "--config", m.runtimeToml())
	logFile := filepath.Join(filepath.Dir(m.tomlPath), "run.log")
	handle, openErr := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if openErr == nil {
		cmd.Stdout = handle
		cmd.Stderr = handle
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	m.cmd = cmd
	return &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}, nil
}

// runtimeToml 运行时配置路径（与原始 toml 分离）
func (m *Manager) runtimeToml() string {
	return filepath.Join(filepath.Dir(m.tomlPath), "kodkod.toml")
}

// Stop 停止子进程
func (m *Manager) Stop() {
	if m.cmd != nil && m.cmd.Process != nil {
		m.cmd.Process.Kill()
		m.cmd = nil
	}
}

// IsRunning 是否正在运行
func (m *Manager) IsRunning() bool {
	return m.cmd != nil && m.cmd.ProcessState == nil
}
