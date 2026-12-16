//go:build linux

// 文件职责：通过 polkit 授权对话框启动独立 Hosts 助手。
package platform

import (
	"context"
	"os/exec"
)

// startElevated 通过 pkexec 请求授权并等待助手完成。
func startElevated(ctx context.Context, executable, requestPath string) error {
	command := exec.CommandContext(ctx, "pkexec", executable, "--cloudray-hosts-helper", requestPath)
	output, err := command.CombinedOutput()
	if err != nil {
		return elevatedCommandError("Linux 授权助手启动失败（需要安装并配置 pkexec）", output, err)
	}
	return nil
}
