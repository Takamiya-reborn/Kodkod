package sysnet

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const savedEnableKey = "ProxyEnableSaved"
const savedServerKey = "ProxyServerSaved"
const savedOverrideKey = "ProxyOverrideSaved"

// IE 代理注册表路径
const registryPath = "Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings"


// getProxyEnable 读取ProxyEnable, 兼容REG_SZ和REG_DWORD两种类型
// (Windows原生写DWORD, kodkod写SZ, 其他代理软件两种都可能写)
func getProxyEnable() string {
	if v := getRegistryValue(registryPath, "ProxyEnable"); v != "" {
		return v
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, registryPath, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	v, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil {
		return ""
	}
	if v == 0 {
		return "0"
	}
	return "1"
}

// clearSaved 删除持久化的原值键
func clearSaved() {
	key, err := registry.OpenKey(registry.CURRENT_USER, registryPath, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	// 值不存在时的报错可忽略
	key.DeleteValue(savedEnableKey)
	key.DeleteValue(savedServerKey)
	key.DeleteValue(savedOverrideKey)
}

// TakeOver 启用系统代理并保存原值
// 返回是否有原代理生效（例如 Clash）
func TakeOver(port int) bool {
	selfAddr := fmt.Sprintf("127.0.0.1:%d", port)
	originalEnable := getProxyEnable()
	originalServer := getRegistryValue(registryPath, "ProxyServer")
	originalOverride := getRegistryValue(registryPath, "ProxyOverride")

	// 上次运行未正常恢复(崩溃/被杀/断电): 当前代理就是kodkod自己的残留,
	// 真实原值已丢失 → 不再把残留存为"原值", 按原本无代理自愈
	staleSaved := getRegistryValue(registryPath, savedServerKey) != ""
	if staleSaved || originalServer == selfAddr {
		clearSaved()
		setRegistryValue(registryPath, "ProxyEnable", "1")
		setRegistryValue(registryPath, "ProxyServer", selfAddr)
		refresh()
		return false
	}

	// 保存原值到注册表（新进程Restore可读）
	if originalEnable != "" && originalEnable != "0" || originalServer != "" {
		setRegistryValue(registryPath, savedEnableKey, originalEnable)
		setRegistryValue(registryPath, savedServerKey, originalServer)
		setRegistryValue(registryPath, savedOverrideKey, originalOverride)
	}

	// 设置系统代理
	setRegistryValue(registryPath, "ProxyEnable", "1")
	setRegistryValue(registryPath, "ProxyServer", selfAddr)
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
	clearSaved()
	refresh()
}
