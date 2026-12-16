//go:build !darwin && !linux && !windows

// 文件职责：为未实现系统授权流程的平台提供明确错误。
package platform

import (
	"context"
	"errors"
)

// startElevated 拒绝在未支持的平台静默执行提权。
func startElevated(context.Context, string, string) error {
	return errors.New("当前平台暂不支持 Hosts 授权助手")
}
