package main

import (
	"context"
	"embed"
	"fmt"
	"os"
	"runtime/debug"
	"strconv"
	"time"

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
		// 提权子进程: 写hosts接管块→刷DNS→守护主进程
		// 参数: hosts-accelerate <ppid> <proxyPort> <domains...>
		if len(os.Args) < 5 {
			os.Exit(1)
		}
		parentPid, _ := strconv.Atoi(os.Args[2])
		proxyPort, _ := strconv.Atoi(os.Args[3])
		domains := os.Args[4:]
		if err := hosts.RunChild(domains); err != nil {
			fmt.Fprintf(os.Stderr, "hosts takeover child failed: %v\n", err)
			os.Exit(1)
		}
		// 守护: 主进程退出(含崩溃/被杀)后以管理员权限兜底清场, 零UAC
		// 清理信号让它在主进程Stop时就开始清, 关机宽限窗口内也来得及
		if parentPid > 0 {
			sysnet.RegisterGuard(os.Getpid())
			sysnet.WaitParentOrSignal(parentPid, func() { cleanupResidue(proxyPort) })
			cleanupResidue(proxyPort) // 主进程退出后的最终清场, 幂等
			sysnet.ClearGuard()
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
		sysnet.CleanPackageManagerResidue(38457)
		sysnet.ClearGuard()
		if err := hosts.Remove(); err != nil {
			// 非管理员shell清不了hosts, 弹UAC子进程清
			if elevErr := hosts.ElevateRemove(); elevErr != nil {
				fmt.Fprintln(os.Stderr, "hosts清理失败(UAC被拒绝?):", elevErr)
				return
			}
			// 轮询等提权子进程清完
			for i := 0; i < 10 && hosts.HasBlock(); i++ {
				time.Sleep(300 * time.Millisecond)
			}
		}
		if hosts.HasBlock() {
			fmt.Fprintln(os.Stderr, "hosts清理未确认: UAC未确认或写入失败, 可重试")
		} else {
			hosts.FlushDns()
			fmt.Println("hosts清理完成")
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
						// 双写: 面板可见 + 文件验尸
						log.Error("engine panic: %v (详见 panic_engine.txt)", rec)
						os.WriteFile("panic_engine.txt", fmt.Appendf(nil, "%v\n%s", rec, debug.Stack()), 0644)
						// panic兜底恢复代理
						engine.Default().Stop()
					}
				}()
				engine.Default().Start()
			}()
			// 关机/注销广播: 宽限窗口内同步清理, 零服务零驱动
			go sysnet.WatchSessionEnd(func() { engine.Default().Stop() })
		},
	})
	println("wails returned nil")
	if err != nil {
		f, ferr := os.Create("wails_error.txt")
		if ferr == nil {
			f.WriteString(err.Error())
			f.Close()
		}
		engine.Default().Stop()
		os.Exit(1)
	}
}

// cleanupResidue 主进程退出后守护子进程的兜底清场: hosts块+代理+git代理+npm/pip配置
// 已恢复过的场景全部幂等: 无块Remove不动, 无残留NeedsProxyRestore为false, git unset无键则无操作
func cleanupResidue(proxyPort int) {
	if err := hosts.Remove(); err == nil {
		hosts.FlushDns()
	}
	if sysnet.NeedsProxyRestore(fmt.Sprintf("127.0.0.1:%d", proxyPort)) {
		sysnet.Restore()
	}
	sysnet.RestoreGitProxy()
	sysnet.CleanPackageManagerResidue(proxyPort)
}
