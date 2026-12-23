package main

import (
	"context"
	"embed"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/engine"
	"github.com/Takamiya-reborn/kodkod/internal/hosts"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/singleinstance"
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
		// panic兜底恢复代理
		engine.Default().Stop()
	}()
	println("main enter")
	// uninstall: 清理残留
	var cmdArg string
	if len(os.Args) > 1 {
		cmdArg = os.Args[1]
	}
	switch cmdArg {
	case "install-cert":
		// 提权子进程: 装CA
		service := &cert.Service{}
		caDir := cert.AppDataCertDir()
		if err := service.LoadFrom(caDir); err != nil {
			os.Exit(1)
		}
		if err := service.InstallCA(); err == nil {
			os.Exit(0)
		}
		os.Exit(1)
	case "uninstall-cert":
		// 提权子进程: 删CA+清文件
		cert.RemoveCA("Kodkod")
		cert.RemoveCAFiles()
		os.Exit(0)
	case "hosts-accelerate":
		// 提权子进程: 写hosts接管块→刷DNS
		domains := os.Args[2:]
		if len(domains) == 0 {
			os.Exit(1)
		}
		if err := hosts.RunChild(domains); err != nil {
			fmt.Fprintf(os.Stderr, "hosts takeover child failed: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	case "hosts-remove":
		// 提权子进程: 清hosts接管块→刷DNS
		if err := hosts.RunRemoveChild(); err != nil {
			fmt.Fprintln(os.Stderr, "hosts清理失败:", err)
			os.Exit(1)
		}
		os.Exit(0)
	case "uninstall":
		cert.RemoveCA("Kodkod")
		sysnet.Restore()
		sysnet.RestoreGitProxy()
		if err := hosts.Remove(); err != nil {
			fmt.Fprintln(os.Stderr, "hosts清理失败(需要管理员权限):", err)
		} else {
			hosts.FlushDns()
		}
		return
	}
	// 单例锁, 防双开互踩代理
	ok, releaseMutex := singleinstance.Acquire()
	if !ok {
		// 已有实例: 唤起主窗口
		singleinstance.SignalShowWindow()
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
			// 隐藏窗口, 保留托盘
			runtime.WindowHide(ctx)
			return true
		},
		OnShutdown: func(ctx context.Context) {
			engine.Default().Stop()
		},
		OnStartup: func(ctx context.Context) {
			theApp.SetCtx(ctx)
			// 二实例唤起主窗口
			go singleinstance.AwaitShowRequests(ctx, func() { ui.ShowWindow(ctx) })
			go func() {
				if err := ui.RunTray(ctx, trayIconFS); err != nil {
					log.Error("tray init failed: %v", err)
				}
			}()
			go func() {
				defer func() {
					if rec := recover(); rec != nil {
						os.WriteFile("panic_engine.txt", fmt.Appendf(nil, "%v\n%s", rec, debug.Stack()), 0644)
						// panic兜底恢复代理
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
