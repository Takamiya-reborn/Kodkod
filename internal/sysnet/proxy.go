package sysnet

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const savedEnableKey = "ProxyEnableSaved"
const savedServerKey = "ProxyServerSaved"
const savedOverrideKey = "ProxyOverrideSaved"
const savedPacKey = "AutoConfigURLSaved"

// IE 代理注册表路径
const registryPath = "Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings"

// getProxyEnable 读ProxyEnable, 兼容REG_SZ/REG_DWORD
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

// deleteRegistryValue 删除单个注册表值, 不存在时静默
func deleteRegistryValue(path string, name string) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	key.DeleteValue(name) // 值不存在报错可忽略
}

// clearSaved 删除持久化的原值键
func clearSaved() {
	key, err := registry.OpenKey(registry.CURRENT_USER, registryPath, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	// 值不存在报错可忽略
	key.DeleteValue(savedEnableKey)
	key.DeleteValue(savedServerKey)
	key.DeleteValue(savedOverrideKey)
	key.DeleteValue(savedPacKey)
}

// stashPac 保存并清除AutoConfigURL: PAC优先级高于固定代理,
// 指向死端口的残留PAC(别的工具没清理)会让浏览器/VSCode绕开kodkod的固定代理, 静默断网
func stashPac() {
	pac := getRegistryValue(registryPath, "AutoConfigURL")
	if pac == "" {
		return
	}
	setRegistryValue(registryPath, savedPacKey, pac)
	deleteRegistryValue(registryPath, "AutoConfigURL")
}

// unstashPac 恢复接管前的AutoConfigURL
func unstashPac() {
	pac := getRegistryValue(registryPath, savedPacKey)
	if pac == "" {
		return
	}
	setRegistryValue(registryPath, "AutoConfigURL", pac)
}

// TakeOver 启用代理并保存原值, 返回是否原有代理
func TakeOver(port int) bool {
	selfAddr := fmt.Sprintf("127.0.0.1:%d", port)
	originalEnable := getProxyEnable()
	originalServer := getRegistryValue(registryPath, "ProxyServer")
	originalOverride := getRegistryValue(registryPath, "ProxyOverride")
	stashPac()

	// 残留自愈: 上次未正常恢复, 残留不当原值
	staleSaved := getRegistryValue(registryPath, savedServerKey) != ""
	if staleSaved || originalServer == selfAddr {
		clearSaved()
		setRegistryDword(registryPath, "ProxyEnable", 1)
		setRegistryValue(registryPath, "ProxyServer", selfAddr)
		refresh()
		return false
	}

	// 保存原值, 供Restore跨进程读
	if originalEnable != "" && originalEnable != "0" || originalServer != "" {
		setRegistryValue(registryPath, savedEnableKey, originalEnable)
		setRegistryValue(registryPath, savedServerKey, originalServer)
		setRegistryValue(registryPath, savedOverrideKey, originalOverride)
	}

	setRegistryDword(registryPath, "ProxyEnable", 1)
	setRegistryValue(registryPath, "ProxyServer", selfAddr)
	if originalOverride != "" {
		setRegistryValue(registryPath, "ProxyOverride", originalOverride)
	}

	// 冲突检测: 原代理生效
	if originalServer != "" && originalEnable != "0" && originalEnable != "" {
		return true
	}
	refresh()
	return false
}

// refresh 通知系统代理已更改
func refresh() {
	wininet := syscall.NewLazyDLL("wininet.dll")
	procSetOpt := wininet.NewProc("InternetSetOptionW")
	// INTERNET_OPTION_PROXY_SETTINGS_CHANGED=95
	procSetOpt.Call(0, 95, 0, 0)
	// INTERNET_OPTION_REFRESH=37
	procSetOpt.Call(0, 37, 0, 0)
}

// Restore 恢复原代理设置, 跨进程可用
func Restore() {
	savedEnable := getRegistryValue(registryPath, savedEnableKey)
	savedServer := getRegistryValue(registryPath, savedServerKey)
	savedOverride := getRegistryValue(registryPath, savedOverrideKey)
	if savedServer != "" {
		// ProxyEnable用REG_DWORD, 兼容旧残值(savedEnable可能来自REG_SZ)
		enable := uint32(0)
		if savedEnable == "1" {
			enable = 1
		}
		setRegistryDword(registryPath, "ProxyEnable", enable)
		setRegistryValue(registryPath, "ProxyServer", savedServer)
		if savedOverride != "" {
			setRegistryValue(registryPath, "ProxyOverride", savedOverride)
		}
	} else {
		// 原本无代理: 直接关闭并删除残留的ProxyServer,
		// 否则死端口值留在注册表, Steam等直接读ProxyServer的进程仍会去连
		setRegistryDword(registryPath, "ProxyEnable", 0)
		deleteRegistryValue(registryPath, "ProxyServer")
	}
	unstashPac()
	clearSaved()
	refresh()
}
