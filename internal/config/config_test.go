// 文件职责：验证配置默认值、校验规则、JSON 持久化和原子保存行为。
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDefaultIsValid 验证默认配置可以直接用于保存。
func TestDefaultIsValid(t *testing.T) {
	config := Default()
	if err := config.Validate(); err != nil {
		t.Fatalf("Default().Validate() error = %v", err)
	}
	if config.Attempts != 10 || config.TestPath != "/" {
		t.Fatalf("默认测速参数不符合规范: %+v", config)
	}
}

// TestLoadOrCreateCreatesDefault 验证首次启动会创建版本化配置文件。
func TestLoadOrCreateCreatesDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", ConfigFileName)
	got, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate() error = %v", err)
	}
	if got.Version != CurrentVersion {
		t.Fatalf("配置版本 = %d, want %d", got.Version, CurrentVersion)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("配置文件未创建: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("读取配置文件信息: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("配置文件权限 = %o, 不应允许其他用户访问", info.Mode().Perm())
	}
}

// TestSaveAndLoadNormalizesCandidates 验证保存和加载会去重并规范 IPv4 文本。
func TestSaveAndLoadNormalizesCandidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), ConfigFileName)
	want := Config{
		Version:        CurrentVersion,
		Domains:        []DomainConfig{{Name: " worker.example.com ", SelectedIP: "192.0.2.1"}},
		Candidates:     []string{"192.0.2.1", "192.0.2.1", "198.51.100.2"},
		Attempts:       10,
		TCPTimeoutMS:   1000,
		HTTPSTimeoutMS: 2500,
		Concurrency:    4,
		TestPath:       "/health",
	}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Domains[0].Name != "worker.example.com" {
		t.Fatalf("域名 = %q, want worker.example.com", got.Domains[0].Name)
	}
	if len(got.Candidates) != 2 {
		t.Fatalf("候选数量 = %d, want 2", len(got.Candidates))
	}
}

// TestValidateRejectsUnsafeValues 验证无效域名、非 IPv4 和范围错误会被拒绝。
func TestValidateRejectsUnsafeValues(t *testing.T) {
	cases := []struct {
		name   string
		modify func(*Config)
	}{
		{name: "domain with scheme", modify: func(config *Config) { config.Domains = []DomainConfig{{Name: "https://example.com"}} }},
		{name: "ipv6 candidate", modify: func(config *Config) { config.Candidates = []string{"2001:db8::1"} }},
		{name: "unsupported attempts", modify: func(config *Config) { config.Attempts = 7 }},
		{name: "unsafe path", modify: func(config *Config) { config.TestPath = "https://example.com" }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			config := Default()
			testCase.modify(&config)
			if err := config.Validate(); err == nil {
				t.Fatal("Validate() unexpectedly succeeded")
			}
		})
	}
}

// TestLoadRejectsUnknownFields 验证配置文件不会静默接受拼写错误的字段。
func TestLoadRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), ConfigFileName)
	data := `{"version":1,"domains":[],"candidates":[],"attempts":10,"tcp_timeout_ms":1000,"https_timeout_ms":2500,"concurrency":1,"test_path":"/","typo":true}`
	if err := os.WriteFile(path, []byte(strings.TrimSpace(data)), 0o600); err != nil {
		t.Fatalf("写入测试配置: %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load() unexpectedly accepted unknown field")
	}
}

// TestLoadRejectsTrailingJSON 验证配置文件只能包含一个 JSON 文档。
func TestLoadRejectsTrailingJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), ConfigFileName)
	data := `{"version":1,"domains":[],"candidates":[],"attempts":10,"tcp_timeout_ms":1000,"https_timeout_ms":2500,"concurrency":1,"test_path":"/"} {}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("写入测试配置: %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load() unexpectedly accepted trailing JSON")
	}
}
