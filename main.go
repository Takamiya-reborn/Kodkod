package main

import (
	"context"
	"embed"

	"github.com/Takamiya-reborn/kodkod/internal/asset"
	"github.com/Takamiya-reborn/kodkod/internal/engine"
	"github.com/Takamiya-reborn/kodkod/internal/ui"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed ui
var assets embed.FS

// 嵌入的第三方产物（build.ps1 生成）
var (
	//go:embed build/dnscrypt-proxy.exe
	dnscryptExe embed.FS
	//go:embed build/dnscrypt-proxy.toml
	dnscryptToml embed.FS
	//go:embed build/WinDivert.dll
	windivertDll embed.FS
	windivertSys64 embed.FS
	//go:embed build/WinDivert32.sys
	windivertSys32 embed.FS
)

func main() {
	asset.SetSource(map[string][]byte{
		"dnscrypt-proxy.exe":  readFile(dnscryptExe),
		"dnscrypt-proxy.toml": readFile(dnscryptToml),
		"WinDivert.dll":       readFile(windivertDll),
		"WinDivert64.sys":     readFile(windivertSys64),
		"WinDivert32.sys":     readFile(windivertSys32),
	})
	theApp := ui.NewApp()
	err := wails.Run(&options.App{
		Title:       "Kodkod",
		Width:       640,
		Height:      480,
		AssetServer: &assetserver.Options{Assets: assets},
		Bind: []interface{}{
			theApp,
		},
		OnBeforeClose: func(ctx context.Context) bool {
			// 关闭窗口隐藏到后台继续运行
			runtime.WindowHide(ctx)
			return true
		},
		OnShutdown: func(ctx context.Context) {
			engine.Default().Stop()
		},
		OnStartup: func(ctx context.Context) {
			theApp.SetCtx(ctx)
			go engine.Default().Start()
		},
	})
	if err != nil {
		panic(err)
	}
}

// readFile 从嵌入FS读取单个文件
func readFile(source embed.FS) []byte {
	entries, _ := source.ReadDir(".")
	for _, entry := range entries {
		data, err := source.ReadFile(entry.Name())
		if err == nil && len(data) > 0 {
			return data
		}
	}
	return nil
}
