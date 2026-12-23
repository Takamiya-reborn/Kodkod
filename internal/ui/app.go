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
	}
}

// ExitApp 退出程序
func (a *App) ExitApp() {
	if a.ctx != nil {
		RequestQuit(a.ctx)
	}
}

// RemoveCertificate 删除CA证书(不退出程序)
// LocalMachine Root未提权删不掉, 走UAC提权子进程全量清理;
// UAC被拒时回退为静默删CurrentUser(完全卸载留由uninstall兜底);
// 磁盘CA文件一并清理; 删除后MITM不再受信任, 下次启动按需自动重装
func (a *App) RemoveCertificate() {
	if err := cert.ElevateRemoveCert(); err != nil {
		log.Warn("elevated cert removal skipped: %v", err)
	}
	cert.RemoveCA("Kodkod")
	cert.RemoveCAFiles()
	// 提权子进程异步删除LocalMachine, 轮询等待全部删除后再返回,
	// 前端刷新时状态才是最终态(否则会短暂显示已信任)
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		if !engine.Default().IsCATrusted() {
			log.Info("ca removed (manual)")
			return
		}
	}
	log.Warn("ca removal not confirmed: UAC未确认或删除失败")
}

// InstallCertificate 手动重装CA证书
// 先把内存CA写回磁盘(删除时文件已清, 提权子进程靠它加载),
// 再UAC提权装LocalMachine + 免提权兜底装CurrentUser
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

// RemoveHostsTakeover 手动清理hosts接管块(提权执行, 持久化策略的配套开关)
// 清理后客户端直连流量不再被接管, 仅代理模式继续生效;
// 轮询确认块真正被清除, 避免UAC被拒时误报成功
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
