package main

import (
	"context"
	"embed"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/engine"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/sysnet"
	"github.com/Takamiya-reborn/kodkod/internal/ui"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed ui
var assets embed.FS

//go:embed build/icon.ico
var trayIconFS embed.FS

func main() {
	defer func() {
		if rec := recover(); rec != nil {
			if err := os.WriteFile("panic_main.txt", fmt.Appendf(nil, "%v\n%s", rec, debug.Stack()), 0644); err != nil {
				fmt.Fprintf(os.Stderr, "write panic_main.txt: %v\npanic: %v\n%s", err, rec, debug.Stack())
			}
		}
		// panic退出也恢复系统代理/git代理, 避免残留污染下次启动
		engine.Default().Stop()
	}()
	println("main enter")
	// uninstall 子命令: 清理残留(证书/代理/git配置)
	var cmdArg string
	if len(os.Args) > 1 {
		cmdArg = os.Args[1]
	}
	switch cmdArg {
	case "install-cert":
		// 提权子进程: 加载已有CA文件并安装
		service := &cert.Service{}
		caDir := cert.AppDataCertDir()
		if err := service.LoadFrom(caDir); err != nil {
			os.Exit(1)
		}
		if err := service.InstallCA(); err == nil {
			os.Exit(0)
		}
		os.Exit(1)
	case "uninstall":
		cert.RemoveCA("Kodkod")
		sysnet.Restore()
		sysnet.RestoreGitProxy()
		return
	}
	println("after uninstall branch")
	// 单例锁: 双开会误报Clash冲突且退出时互相踩掉代理设置
	ok, releaseMutex := acquireSingleInstance()
	if !ok {
		// 已有实例在跑: 唤起其主窗口再退出, 避免用户以为程序没反应
		SignalShowWindow()
		return
	}
	defer releaseMutex()
	theApp := ui.NewApp()
	err := wails.Run(&options.App{
		Title:       "Kodkod",
		Width:       640,
		Height:      480,
		StartHidden: false,
		AssetServer: &assetserver.Options{Assets: assets},
		Bind: []interface{}{
			theApp,
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if !ui.ShouldHideOnClose() {
				return false
			}
			// 关闭窗口但保留程序和托盘图标。
			runtime.WindowHide(ctx)
			return true
		},
		OnShutdown: func(ctx context.Context) {
			engine.Default().Stop()
		},
		OnStartup: func(ctx context.Context) {
			theApp.SetCtx(ctx)
			// 第二实例双击启动时唤起主窗口
			go AwaitShowRequests(ctx, func() { ui.ShowWindow(ctx) })
			go func() {
				if err := ui.RunTray(ctx, trayIconFS); err != nil {
					log.Error("tray init failed: %v", err)
				}
			}()
			go func() {
				defer func() {
					if rec := recover(); rec != nil {
						os.WriteFile("panic_engine.txt", fmt.Appendf(nil, "%v\n%s", rec, debug.Stack()), 0644)
						// Start中途panic(可能已接管代理)也要恢复
						engine.Default().Stop()
					}
				}()
				engine.Default().Start()
			}()
		},
	})
	println("wails returned nil")
	if err != nil {
		f, ferr := os.Create("wails_error.txt")
		if ferr == nil {
			f.WriteString(err.Error())
			f.Close()
		}
		os.Exit(1)
	}
}
