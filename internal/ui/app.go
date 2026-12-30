package ui

import (
	"context"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/engine"
	"github.com/Takamiya-reborn/kodkod/internal/hosts"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var exitRequested atomic.Bool

// Version 版本号, release脚本经ldflags注入
var Version = "dev"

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
			"time":  line.Time.Format("[15:04:05]"),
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
		"domainGroups": info.DomainGroups,
		"caTrusted":    info.CATrusted,
		"version":      Version,
	}
}

// ExitApp 退出程序
func (a *App) ExitApp() {
	if a.ctx != nil {
		RequestQuit(a.ctx)
	}
}

// RemoveCertificate 删除CA证书: UAC提权, 拒绝时回退CurrentUser
func (a *App) RemoveCertificate() {
	if err := cert.ElevateRemoveCert(); err != nil {
		log.Warn("elevated cert removal skipped: %v", err)
	}
	cert.RemoveCA("Kodkod")
	cert.RemoveCAFiles()
	// 轮询等删除完成, 前端才见最终态
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		if !engine.Default().IsCATrusted() {
			log.Info("ca removed (manual)")
			return
		}
	}
	log.Warn("ca removal not confirmed: UAC未确认或删除失败")
}

// InstallCertificate 重装CA: 写回磁盘, UAC装LocalMachine+CurrentUser兜底
func (a *App) InstallCertificate() {
	if !engine.Default().SaveCA() {
		log.Warn("ca install skipped: no CA in memory")
		return
	}
	if err := cert.ElevateInstallCert(); err != nil {
		log.Warn("elevated cert install skipped: %v", err)
	}
	if engine.Default().ReinstallCA() {
		log.Info("ca installed (manual)")
	}
}

// IsCATrusted 查询CA信任状态(前端安装进度轮询用)
func (a *App) IsCATrusted() bool {
	return engine.Default().IsCATrusted()
}

// RemoveHostsTakeover 提权清理hosts接管块, 轮询确认
func (a *App) RemoveHostsTakeover() {
	if !hosts.HasBlock() {
		log.Info("hosts cleanup skipped: no takeover block")
		return
	}
	if err := hosts.ElevateRemove(); err != nil {
		log.Warn("hosts cleanup skipped: %v", err)
		return
	}
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		if !hosts.HasBlock() {
			log.Info("hosts cleanup confirmed")
			return
		}
	}
	log.Warn("hosts cleanup not confirmed: UAC未确认或清理失败")
}

// OpenHostsLocation 在资源管理器中打开hosts文件并选中它
func (a *App) OpenHostsLocation() {
	if err := exec.Command("explorer", "/select,", hosts.Path()).Start(); err != nil {
		log.Warn("open hosts location failed: %v", err)
	}
}

// OpenEnvVarsEditor 打开Windows环境变量编辑器(用户级+系统级)
func (a *App) OpenEnvVarsEditor() {
	if err := exec.Command("rundll32", "sysdm.cpl,EditEnvironmentVariables").Start(); err != nil {
		log.Warn("open env editor failed: %v", err)
	}
}

// RequestQuit 标记显式退出, 绕过窗口隐藏
func RequestQuit(ctx context.Context) {
	exitRequested.Store(true)
	runtime.Quit(ctx)
}

// ShouldHideOnClose 未显式退出则隐藏窗口
func ShouldHideOnClose() bool {
	return !exitRequested.Load()
}

// ShowWindow 显示窗口
func ShowWindow(ctx context.Context) {
	runtime.WindowShow(ctx)
}
