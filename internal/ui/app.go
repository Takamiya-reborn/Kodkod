package ui

import (
	"context"
	"sync/atomic"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/engine"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var exitRequested atomic.Bool

// App Wails 绑定
type App struct {
	ctx context.Context
}

// NewApp 创建 App
func NewApp() *App {
	return &App{}
}

// SetCtx 设置上下文
func (a *App) SetCtx(ctx context.Context) {
	a.ctx = ctx
}

// GetFlowStatistics 获取流量统计
func (a *App) GetFlowStatistics() map[string]interface{} {
	stats := engine.Default().StatsSummary()
	return map[string]interface{}{
		"totalRead":  stats.TotalRead,
		"totalWrite": stats.TotalWrite,
		"readRate":   stats.ReadRate,
		"writeRate":  stats.WriteRate,
	}
}

// GetLogs 获取最近日志
func (a *App) GetLogs() []map[string]interface{} {
	lines := log.Default().Recent(300)
	result := make([]map[string]interface{}, 0)
	for _, line := range lines {
		result = append(result, map[string]interface{}{
			"time":  line.Time.Format("15:04:05"),
			"level": line.Level,
			"text":  line.Text,
		})
	}
	return result
}

// GetSettings 获取设置页信息
func (a *App) GetSettings() map[string]interface{} {
	info := engine.Default().GetSettingsInfo()
	return map[string]interface{}{
		"proxyAddress": info.ProxyAddress,
		"fallbackDns":  info.FallbackDns,
		"domainCount":  info.DomainCount,
		"caTrusted":    info.CATrusted,
	}
}

// ExitApp 退出程序
func (a *App) ExitApp() {
	if a.ctx != nil {
		RequestQuit(a.ctx)
	}
}

// RemoveCertificate 删除CA证书并清理退出
// 信任清理: CurrentUser经注册表静默删除,LocalMachine尽力而为(未提权时留由uninstall清理);
// 同时清理磁盘CA文件并恢复系统代理,然后退出程序(证书已删,MITM不再可用)
func (a *App) RemoveCertificate() {
	cert.RemoveCA("Kodkod")
	cert.RemoveCAFiles()
	engine.Default().Stop()
	if a.ctx != nil {
		RequestQuit(a.ctx)
	}
}

// RequestQuit 标记为显式退出，避免被窗口隐藏逻辑拦截。
func RequestQuit(ctx context.Context) {
	exitRequested.Store(true)
	runtime.Quit(ctx)
}

// ShouldHideOnClose 判断普通关闭操作是否应隐藏窗口。
func ShouldHideOnClose() bool {
	return !exitRequested.Load()
}

// ShowWindow 显示窗口
func ShowWindow(ctx context.Context) {
	runtime.WindowShow(ctx)
}
