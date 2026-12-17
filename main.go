// 文件职责：初始化日志、准备用户配置目录并启动 CloudRay 桌面窗口。
package main

import (
	_ "embed"
	"log/slog"
	"os"
	"path/filepath"

	cloudrayapp "cloudray/internal/app"
	"cloudray/internal/config"
	"cloudray/internal/hosts"
	"cloudray/internal/platform"
	"cloudray/ui"
	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"
)

// appIcon 将打包用的同一张图标嵌入程序，启动时无需依赖工作目录。
//
//go:embed assets/icon.png
var appIcon []byte

// main 是 CloudRay 桌面应用的启动入口。
func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(logger)
	if len(os.Args) == 3 && os.Args[1] == "--cloudray-hosts-helper" {
		if err := platform.HandleHostsHelper(os.Args[2]); err != nil {
			logger.Error("Hosts 授权助手执行失败", "error", err)
			os.Exit(1)
		}
		return
	}

	userConfigDir, err := os.UserConfigDir()
	if err != nil {
		logger.Error("无法确定用户配置目录", "error", err)
		os.Exit(1)
	}
	appConfigDir := config.AppConfigDir(userConfigDir)
	if err := config.EnsureDir(appConfigDir); err != nil {
		logger.Error("无法创建 CloudRay 配置目录", "path", appConfigDir, "error", err)
		os.Exit(1)
	}
	configPath := config.AppConfigPath(userConfigDir)
	settings, err := config.LoadOrCreate(configPath)
	if err != nil {
		logger.Error("无法加载 CloudRay 配置", "error", err)
		os.Exit(1)
	}
	service, err := cloudrayapp.NewService(configPath, settings)
	if err != nil {
		logger.Error("无法初始化 CloudRay 应用服务", "error", err)
		os.Exit(1)
	}
	hostsPath, err := platform.HostsPath()
	if err != nil {
		logger.Error("无法确定 Hosts 文件路径", "error", err)
		os.Exit(1)
	}
	hostsManager, err := hosts.NewManager(hostsPath, filepath.Join(appConfigDir, "hosts-backups"))
	if err != nil {
		logger.Error("无法初始化 Hosts 管理器", "error", err)
		os.Exit(1)
	}

	application := fyneapp.NewWithID("io.cloudray.desktop")
	application.SetIcon(fyne.NewStaticResource("icon.png", appIcon))
	window := application.NewWindow("CloudRay")
	window.Resize(fyne.NewSize(960, 640))
	content, cancel := ui.NewHome(service, hostsManager, appConfigDir, window)
	window.SetContent(content)
	window.SetOnClosed(cancel)
	window.ShowAndRun()
}
