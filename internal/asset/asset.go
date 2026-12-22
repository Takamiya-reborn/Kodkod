package asset

import (
	"os"
	"path/filepath"
)

var (
	files    map[string][]byte
	baseDir  string
)

// SetSource 注入嵌入的第三方文件（文件名 -> 内容）
func SetSource(source map[string][]byte) {
	files = source
}

// runtimeDir 运行时目录
const runtimeDir = "dnscrypt-proxy"

// ExtractAll 提取缺失的文件到工作目录
// 返回 dnscrypt 所在目录与 WinDivert 所在目录
func ExtractAll(base string) (string, string, error) {
	dnscryptDir := filepath.Join(base, "dnscrypt-proxy")
	windivertDir := filepath.Join(base, "windivert")
	os.MkdirAll(dnscryptDir, 0755)
	os.MkdirAll(windivertDir, 0755)
	var err error
	for name, data := range files {
		target := filepath.Join(dnscryptDir, name)
		if name == runtimeDir {
			continue
		}
		if isWinDivert(name) {
			target = filepath.Join(windivertDir, name)
		}
		if _, statErr := os.Stat(target); statErr == nil {
			continue
		}
		if writeErr := os.WriteFile(target, data, 0644); writeErr != nil && err == nil {
			err = writeErr
		}
	}
	return dnscryptDir, windivertDir, err
}
// isWinDivert 判断是否为 WinDivert 产物
func isWinDivert(name string) bool {
	switch name {
	case "WinDivert.dll", "WinDivert64.sys", "WinDivert32.sys":
		return true
	}
	return false
}
