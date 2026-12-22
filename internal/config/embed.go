package config

import (
	"embed"
	"io/fs"
)

//go:embed appsettings/*.json
var appFS embed.FS

// AppFS 获取 embedded 配置文件
func AppFS() fs.FS {
	sub, err := fs.Sub(appFS, "appsettings")
	if err != nil {
		return nil
	}
	return sub
}
