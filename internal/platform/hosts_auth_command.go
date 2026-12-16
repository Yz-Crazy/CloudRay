// 文件职责：统一包装各平台授权命令的错误信息。
package platform

import (
	"fmt"
	"strings"
)

// elevatedCommandError 在系统命令失败时保留可诊断信息并提示用户取消可能性。
func elevatedCommandError(message string, output []byte, err error) error {
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		return fmt.Errorf("%s：%w（可能是用户取消授权）", message, err)
	}
	return fmt.Errorf("%s：%w：%s", message, err, detail)
}
