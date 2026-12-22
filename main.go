package main

import (
	"context"
	"embed"

	"github.com/Takamiya-reborn/kodkod/internal/app"
	"github.com/Takamiya-reborn/kodkod/internal/engine"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed frontend/dist
var assets embed.FS

func main() {
	RegisterAssets()
	theApp := app.NewApp()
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
