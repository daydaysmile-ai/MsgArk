package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"msgark/internal/multiinstance"
	"msgark/internal/uiapp"
	"msgark/internal/updater"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// Version and GitHubRepo are injected at build time via -ldflags in GitHub Actions releases.
var (
	Version    = "v1.0.0"
	GitHubRepo = "daydaysmile-ai/MsgArk"
)

func writeCrashLog(r any) {
	base := os.Getenv("APPDATA")
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "MsgArk")
	_ = os.MkdirAll(dir, 0o755)
	logPath := filepath.Join(dir, "crash.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "=== %s ===\npanic: %v\n%s\n\n", time.Now().Format(time.RFC3339), r, debug.Stack())
}

func main() {
	defer func() {
		if r := recover(); r != nil {
			writeCrashLog(r)
			os.Exit(1)
		}
	}()
	updater.CleanupOldBinary()

	err := app.RunApplication(func(application *app.Application) error {
		var winDelivery app.Delivery
		model := uiapp.NewModelWithBuild(Version, GitHubRepo)

		var win *app.Window
		trayActive := false

		cfg := uiapp.NewConfig(model, &winDelivery)
		cfg.OnCloseRequest = func(allow func()) {
			if trayActive && model.CloseToTrayEnabled() && win != nil {
				win.Hide()
				return
			}
			allow()
		}

		var canvas gfx.Canvas
		var openErr error
		win, openErr = application.OpenWindow(cfg, &canvas)
		if openErr != nil {
			return openErr
		}

		// Register Windows system tray icon (gracefully skipped when unavailable, e.g. headless mode).
		if os.Getenv("VIVA_HEADLESS") == "" {
			icon := uiapp.BuildWindowIcon(256).StatusIcon(32)
			if _, err := application.AddStatusItem(app.StatusItemConfig{
				Tooltip: "MsgArk 信舟 — 防撤回 · 多开 · 数据管理",
				Icon:    icon,
				OnClick: func(app.StatusClick) {
					if win != nil {
						win.Show()
					}
				},
				Menu: func() []app.MenuItem {
					return []app.MenuItem{
						{
							Title: "显示 MsgArk 信舟",
							OnSelect: func() {
								if win != nil {
									win.Show()
								}
							},
						},
						{Separator: true},
						{
							Title: "一键解除互斥并多开微信",
							OnSelect: func() {
								go func() {
									procs, err := multiinstance.ListWeChatProcesses()
									closed := 0
									if err == nil {
										for _, p := range procs {
											n, _ := multiinstance.CloseMutexHandles(p.PID)
											closed += n
										}
									}
									exe := model.DefaultWeChatExe()
									if exe != "" {
										_ = multiinstance.LaunchInstance(exe)
									}
									model.ToastFromTray("快捷多开已执行", fmt.Sprintf("已解除 %d 个互斥句柄", closed), ui.ToastSuccess)
								}()
							},
						},
						{
							Title: "启动新微信实例",
							OnSelect: func() {
								if exe := model.DefaultWeChatExe(); exe != "" {
									if err := multiinstance.LaunchInstance(exe); err != nil {
										model.ToastFromTray("启动失败", err.Error(), ui.ToastError)
									}
								}
							},
						},
						{Separator: true},
						{
							Title:   "关闭窗口时最小化到托盘",
							Checked: model.CloseToTrayEnabled(),
							OnSelect: func() {
								model.ToggleCloseToTray()
							},
						},
						{
							Title: "退出 MsgArk",
							OnSelect: func() {
								application.Quit()
							},
						},
					}
				},
			}); err == nil {
				trayActive = true
				model.SetTrayAvailable(true)
			}
			// Perform one quiet background check for newer patch.json rules on startup.
			model.StartQuietRuleCheck()
		}

		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}
