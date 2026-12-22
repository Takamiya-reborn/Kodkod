package sysnet

import (
	"fmt"
	"syscall"
)

const savedEnableKey = "ProxyEnableSaved"
const savedServerKey = "ProxyServerSaved"
const savedOverrideKey = "ProxyOverrideSaved"

// IE 代理注册表路径
const registryPath = "Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings"


// TakeOver 启用系统代理并保存原值
// 返回是否有原代理生效（例如 Clash）
func TakeOver(port int) bool {
	originalEnable := getRegistryValue(registryPath, "ProxyEnable")
	originalServer := getRegistryValue(registryPath, "ProxyServer")
	originalOverride := getRegistryValue(registryPath, "ProxyOverride")

	// 保存原值到注册表（新进程Restore可读）
	if originalEnable != "" && originalEnable != "0" || originalServer != "" {
		setRegistryValue(registryPath, savedEnableKey, originalEnable)
		setRegistryValue(registryPath, savedServerKey, originalServer)
		setRegistryValue(registryPath, savedOverrideKey, originalOverride)
	}

	// 设置系统代理
	setRegistryValue(registryPath, "ProxyEnable", "1")
	setRegistryValue(registryPath, "ProxyServer", fmt.Sprintf("127.0.0.1:%d", port))
	if originalOverride != "" {
		setRegistryValue(registryPath, "ProxyOverride", originalOverride)
	}

	// 冲突检测：原代理已在生效
	if originalServer != "" && originalEnable != "0" && originalEnable != "" {
		return true
	}
	refresh()
	return false
}

// refresh 通知系统代理设置已更改
func refresh() {
	wininet := syscall.NewLazyDLL("wininet.dll")
	procSetOpt := wininet.NewProc("InternetSetOptionW")
	// INTERNET_OPTION_PROXY_SETTINGS_CHANGED=95
	procSetOpt.Call(0, 95, 0, 0)
	// INTERNET_OPTION_REFRESH=37
	procSetOpt.Call(0, 37, 0, 0)
}

// Restore 恢复原系统代理设置（跨进程可用）
func Restore() {
	savedEnable := getRegistryValue(registryPath, savedEnableKey)
	savedServer := getRegistryValue(registryPath, savedServerKey)
	savedOverride := getRegistryValue(registryPath, savedOverrideKey)
	if savedServer != "" {
		setRegistryValue(registryPath, "ProxyEnable", savedEnable)
		setRegistryValue(registryPath, "ProxyServer", savedServer)
		if savedOverride != "" {
			setRegistryValue(registryPath, "ProxyOverride", savedOverride)
		}
	} else {
		// 接管时原本无代理 → 关闭代理
		setRegistryValue(registryPath, "ProxyEnable", "0")
	}
	// 清理持久键
	setRegistryValue(registryPath, savedEnableKey, "")
	setRegistryValue(registryPath, savedServerKey, "")
	setRegistryValue(registryPath, savedOverrideKey, "")
	refresh()
}
