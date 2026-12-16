// 文件职责：验证 CloudRay 配置目录的路径和创建行为。
package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAppConfigDir 验证应用配置目录位于用户配置目录之下。
func TestAppConfigDir(t *testing.T) {
	got := AppConfigDir(filepath.Join("home", "config"))
	want := filepath.Join("home", "config", "CloudRay")
	if got != want {
		t.Fatalf("AppConfigDir() = %q, want %q", got, want)
	}
}

// TestEnsureDir 验证配置目录可被创建并具有私有访问权限。
func TestEnsureDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "CloudRay")
	if err := EnsureDir(path); err != nil {
		t.Fatalf("EnsureDir() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config directory: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("EnsureDir() created a non-directory at %q", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("config directory permissions = %o, want no group/other access", info.Mode().Perm())
	}
}

// TestEnsureDirRestrictsExistingDirectory 收紧已有配置目录，避免提权助手备份泄露给其他用户。
func TestEnsureDirRestrictsExistingDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "CloudRay")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("创建测试配置目录: %v", err)
	}
	if err := EnsureDir(path); err != nil {
		t.Fatalf("EnsureDir() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config directory: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("配置目录权限 = %o，期望仅所有者可访问", info.Mode().Perm())
	}
}
