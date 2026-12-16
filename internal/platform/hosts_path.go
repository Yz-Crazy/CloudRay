// 文件职责：集中解析当前操作系统的 Hosts 文件路径。
package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// HostsPath 返回当前操作系统默认 Hosts 文件路径；不支持的平台明确报错。
func HostsPath() (string, error) {
	switch runtime.GOOS {
	case "darwin", "linux":
		return "/etc/hosts", nil
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			return "", errors.New("无法确定 Windows 系统目录（SystemRoot 为空）")
		}
		return filepath.Join(root, "System32", "drivers", "etc", "hosts"), nil
	default:
		return "", errors.New("当前操作系统暂不支持 Hosts 管理")
	}
}
