package main

import (
	"embed"

	"github.com/Takamiya-reborn/kodkod/internal/asset"
)

//go:embed all:third_party/assets/dnscrypt-proxy
var dnscryptFS embed.FS

//go:embed all:third_party/assets/windivert
var windivertFS embed.FS

// RegisterAssets 注册第三方资源（third_party 目录，项目根目录下）
func RegisterAssets() {
	asset.SetSource(dnscryptFS, windivertFS)
}
