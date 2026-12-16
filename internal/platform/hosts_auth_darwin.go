//go:build darwin

// 文件职责：通过 macOS 管理员授权对话框启动独立 Hosts 助手。
package platform

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
)

// startElevated 通过系统授权对话框启动助手，并等待其完成。
func startElevated(ctx context.Context, executable, requestPath string) error {
	shellCommand := "exec " + shellQuote(executable) + " --cloudray-hosts-helper " + shellQuote(requestPath)
	script := "do shell script " + strconv.Quote(shellCommand) + " with administrator privileges"
	command := exec.CommandContext(ctx, "osascript", "-e", script)
	output, err := command.CombinedOutput()
	if err != nil {
		return elevatedCommandError("macOS 授权助手启动失败", output, err)
	}
	return nil
}

// shellQuote 将参数安全编码为单个 POSIX Shell 参数。
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
