//go:build windows

// 文件职责：通过 Windows UAC 启动独立 Hosts 助手。
package platform

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"os/exec"
	"strings"
	"unicode/utf16"
)

// startElevated 通过 UAC 启动助手并等待操作结束。
func startElevated(ctx context.Context, executable, requestPath string) error {
	helperArguments := "--cloudray-hosts-helper \"" + escapePowerShell(requestPath) + "\""
	arguments := "'" + escapePowerShell(helperArguments) + "'"
	script := "$p=Start-Process -FilePath '" + escapePowerShell(executable) + "' -ArgumentList " + arguments + " -Verb RunAs -Wait -PassThru; if ($p.ExitCode -ne 0) { exit $p.ExitCode }"
	encodedScript := encodePowerShell(script)
	command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodedScript)
	output, err := command.CombinedOutput()
	if err != nil {
		return elevatedCommandError("Windows UAC 授权助手启动失败", output, err)
	}
	return nil
}

// escapePowerShell 转义 PowerShell 单引号字符串中的引号。
func escapePowerShell(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}

// encodePowerShell 按 PowerShell 约定生成 UTF-16LE Base64 命令。
func encodePowerShell(script string) string {
	encoded := utf16.Encode([]rune(script))
	bytes := make([]byte, len(encoded)*2)
	for index, value := range encoded {
		binary.LittleEndian.PutUint16(bytes[index*2:], value)
	}
	return base64.StdEncoding.EncodeToString(bytes)
}
