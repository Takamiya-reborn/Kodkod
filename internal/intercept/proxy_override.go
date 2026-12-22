package intercept

import (
	"strings"
	"syscall"
)

// Env 系统代理修改器
// 将配置域名追加到 Internet Settings 的 ProxyOverride
type Env struct {
	domains []string
}

// NewEnv 创建代理冲突解决器
func NewEnv(domains []string) *Env {
	return &Env{domains: domains}
}

// registryPath Internet Settings
const registryPath = "Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings"

// Solve 将域名加入 ProxyOverride
func (e *Env) Solve() error {
	items := map[string]bool{}
	for _, domain := range e.domains {
		items[domain] = true
	}
	for _, item := range readProxyOverride() {
		items[item] = true
	}
	return writeProxyOverride(items)
}

// Restore 从 ProxyOverride 移除域名
func (e *Env) Restore() {
	items := map[string]bool{}
	for _, item := range readProxyOverride() {
		items[item] = true
	}
	for _, domain := range e.domains {
		delete(items, domain)
	}
	writeProxyOverride(items)
}

// readProxyOverride 读取当前 ProxyOverride 值
func readProxyOverride() []string {
	value := getRegistryValue(registryPath, "ProxyOverride")
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ";")
	result := make([]string, 0)
	for _, item := range parts {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

// writeProxyOverride 写入 ProxyOverride 并通知系统刷新
func writeProxyOverride(items map[string]bool) error {
	values := make([]string, 0)
	for item := range items {
		values = append(values, item)
	}
	setRegistryValue(registryPath, "ProxyOverride", strings.Join(values, ";"))
	// InternetSetOption 通知代理设置已更改
	refreshProxySettings()
	return nil
}

// refreshProxySettings 刷新系统代理
func refreshProxySettings() {
	shell32 := syscall.NewLazyDLL("wininet.dll")
	procSetOpt := shell32.NewProc("InternetSetOptionW")
	// INTERNET_OPTION_PROXY_SETTINGS_CHANGED=95, INTERNET_OPTION_REFRESH=37
	procSetOpt.Call(0, 95, 0, 0)
	procSetOpt.Call(0, 37, 0, 0)
}
