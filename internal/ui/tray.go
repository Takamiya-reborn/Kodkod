package ui

import (
	"context"
	"embed"
	"fmt"

	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/energye/systray"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// RunTray 启动托盘事件循环，直到用户选择退出。
func RunTray(ctx context.Context, iconFS embed.FS) error {
	icon, err := readIcon(iconFS)
	if err != nil {
		return fmt.Errorf("read tray icon: %w", err)
	}

	systray.Run(func() {
		systray.SetOnClick(func(_ systray.IMenu) {
			runtime.WindowShow(ctx)
		})
		systray.SetOnRClick(func(menu systray.IMenu) {
			if menu == nil {
				log.Error("tray context menu is unavailable")
				return
			}
			if err := menu.ShowMenu(); err != nil {
				log.Error("show tray context menu failed: %v", err)
			}
		})
		systray.SetIcon(icon)
		systray.SetTooltip("Kodkod")
		showMenu := systray.AddMenuItem("显示", "显示主窗口")
		showMenu.Click(func() {
			runtime.WindowShow(ctx)
		})
		quitMenu := systray.AddMenuItem("退出", "退出程序")
		quitMenu.Click(func() {
			systray.Quit()
		})
	}, func() {
		RequestQuit(ctx)
	})
	return nil
}

// readIcon 读取嵌入图标
func readIcon(fsys embed.FS) ([]byte, error) {
	data, err := fsys.ReadFile("build/icon.ico")
	return data, err
}
