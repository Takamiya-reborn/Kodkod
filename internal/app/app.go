package app

import (
	"context"

	"github.com/Takamiya-reborn/kodkod/internal/alog"
	"github.com/Takamiya-reborn/kodkod/internal/engine"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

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
	lines := alog.Default().Recent(300)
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

// ExitApp 退出程序
func (a *App) ExitApp() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// ShowWindow 显示窗口
func ShowWindow(ctx context.Context) {
	runtime.WindowShow(ctx)
}
