// 文件职责：集中定义 CloudRay 用户配置目录的位置和创建行为。
package config

import (
	"os"
	"path/filepath"
)

// AppConfigDir 返回用户配置根目录下的 CloudRay 专属目录。
func AppConfigDir(userConfigDir string) string {
	return filepath.Join(userConfigDir, "CloudRay")
}

// EnsureDir 创建配置目录，并限制目录权限仅当前用户可访问。
func EnsureDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return err
	}
	return nil
}
