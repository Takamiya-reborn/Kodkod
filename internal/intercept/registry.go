package intercept

import (

	"golang.org/x/sys/windows/registry"
)

// getRegistryValue 读取 HKCU 注册表字符串值
func getRegistryValue(path string, name string) string {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, _ := key.GetStringValue(name)
	return value
}

// setRegistryValue 写入 HKCU 注册表字符串值
func setRegistryValue(path string, name string, value string) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	key.SetStringValue(name, value)
}
