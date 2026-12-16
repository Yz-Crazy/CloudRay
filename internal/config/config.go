// 文件职责：定义版本化配置、默认值、输入校验和 JSON 持久化。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	// CurrentVersion 是当前支持的配置格式版本。
	CurrentVersion = 1
	// DefaultAttempts 是正式测速的默认采样次数。
	DefaultAttempts = 10
	// DefaultTCPTimeoutMS 是 TCP 初筛的默认超时时间。
	DefaultTCPTimeoutMS = 1000
	// DefaultHTTPSTimeoutMS 是 HTTPS 探测的默认超时时间。
	DefaultHTTPSTimeoutMS = 2500
	// DefaultConcurrency 是测速任务的默认并发上限。
	DefaultConcurrency = 32
	// DefaultTestPath 是 HTTPS 探测使用的默认路径。
	DefaultTestPath = "/"
	// ConfigFileName 是用户配置文件的固定文件名。
	ConfigFileName = "config.json"
)

// DomainConfig 保存一个 Workers 自定义域名及其手动选择。
type DomainConfig struct {
	Name       string `json:"name"`        // Workers 自定义域名。
	SelectedIP string `json:"selected_ip"` // 用户确认的候选 IP，可为空。
}

// Config 保存 CloudRay 的用户配置和测速参数。
type Config struct {
	Version        int            `json:"version"`          // 配置格式版本。
	Domains        []DomainConfig `json:"domains"`          // 独立测速和排名的域名列表。
	Candidates     []string       `json:"candidates"`       // 用户额外提供的 IPv4 候选。
	Attempts       int            `json:"attempts"`         // 每个域名和候选的采样次数。
	TCPTimeoutMS   int            `json:"tcp_timeout_ms"`   // TCP 初筛超时，单位为毫秒。
	HTTPSTimeoutMS int            `json:"https_timeout_ms"` // HTTPS 探测超时，单位为毫秒。
	Concurrency    int            `json:"concurrency"`      // 同时运行的最大任务数。
	TestPath       string         `json:"test_path"`        // HTTPS 探测路径。
}

// Default 返回符合首版规范的默认配置。
func Default() Config {
	return Config{
		Version:        CurrentVersion,
		Domains:        []DomainConfig{},
		Candidates:     []string{},
		Attempts:       DefaultAttempts,
		TCPTimeoutMS:   DefaultTCPTimeoutMS,
		HTTPSTimeoutMS: DefaultHTTPSTimeoutMS,
		Concurrency:    DefaultConcurrency,
		TestPath:       DefaultTestPath,
	}
}

// AppConfigPath 返回 CloudRay 配置文件的完整路径。
func AppConfigPath(userConfigDir string) string {
	return filepath.Join(AppConfigDir(userConfigDir), ConfigFileName)
}

// LoadOrCreate 读取已有配置；文件不存在时创建默认配置。
func LoadOrCreate(path string) (Config, error) {
	config, err := Load(path)
	if err == nil {
		return config, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}
	config = Default()
	if err := Save(path, config); err != nil {
		return Config{}, err
	}
	return config, nil
}

// Load 从 JSON 文件读取配置并执行格式和业务校验。
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var config Config
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("解析配置文件: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, errors.New("配置文件包含多段 JSON 数据")
		}
		return Config{}, fmt.Errorf("解析配置文件尾部: %w", err)
	}
	config.normalize()
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

// Save 校验配置后使用同目录临时文件和原子替换持久化 JSON。
func Save(path string, config Config) error {
	config.normalize()
	if err := config.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("编码配置文件: %w", err)
	}
	data = append(data, '\n')

	directory := filepath.Dir(path)
	if err := EnsureDir(directory); err != nil {
		return fmt.Errorf("创建配置目录: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("创建配置临时文件: %w", err)
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("设置配置文件权限: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("写入配置文件: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("同步配置文件: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("关闭配置文件: %w", err)
	}
	if err := os.Rename(temporaryName, path); err != nil {
		return fmt.Errorf("替换配置文件: %w", err)
	}
	return nil
}

// Validate 检查配置版本、域名、候选 IP 和测速参数是否安全可用。
func (config Config) Validate() error {
	if config.Version != CurrentVersion {
		return fmt.Errorf("不支持的配置版本 %d，当前版本为 %d", config.Version, CurrentVersion)
	}
	if len(config.Domains) > 100 {
		return errors.New("域名数量不能超过 100 个")
	}
	seenDomains := make(map[string]struct{}, len(config.Domains))
	for index, domain := range config.Domains {
		if err := validateDomain(domain.Name); err != nil {
			return fmt.Errorf("domains[%d].name: %w", index, err)
		}
		if domain.SelectedIP != "" {
			if err := validateIPv4(domain.SelectedIP); err != nil {
				return fmt.Errorf("domains[%d].selected_ip: %w", index, err)
			}
		}
		if _, exists := seenDomains[strings.ToLower(domain.Name)]; exists {
			return fmt.Errorf("域名重复: %q", domain.Name)
		}
		seenDomains[strings.ToLower(domain.Name)] = struct{}{}
	}
	if len(config.Candidates) > 10000 {
		return errors.New("自定义候选 IP 数量不能超过 10000 个")
	}
	for index, candidate := range config.Candidates {
		if err := validateIPv4(candidate); err != nil {
			return fmt.Errorf("candidates[%d]: %w", index, err)
		}
	}
	if config.Attempts != 5 && config.Attempts != 10 && config.Attempts != 20 && config.Attempts != 30 {
		return errors.New("attempts 必须是 5、10、20 或 30")
	}
	if config.TCPTimeoutMS < 100 || config.TCPTimeoutMS > 60000 {
		return errors.New("tcp_timeout_ms 必须在 100 到 60000 之间")
	}
	if config.HTTPSTimeoutMS < 100 || config.HTTPSTimeoutMS > 120000 {
		return errors.New("https_timeout_ms 必须在 100 到 120000 之间")
	}
	if config.Concurrency < 1 || config.Concurrency > 256 {
		return errors.New("concurrency 必须在 1 到 256 之间")
	}
	if err := validateTestPath(config.TestPath); err != nil {
		return fmt.Errorf("test_path: %w", err)
	}
	return nil
}

// normalize 去除配置中重复的候选，并统一可安全统一的字符串表示。
func (config *Config) normalize() {
	seenCandidates := make(map[string]struct{}, len(config.Candidates))
	uniqueCandidates := make([]string, 0, len(config.Candidates))
	for _, candidate := range config.Candidates {
		parsed, err := netip.ParseAddr(candidate)
		if err == nil && parsed.Is4() {
			candidate = parsed.String()
		}
		if _, exists := seenCandidates[candidate]; exists {
			continue
		}
		seenCandidates[candidate] = struct{}{}
		uniqueCandidates = append(uniqueCandidates, candidate)
	}
	config.Candidates = uniqueCandidates
	for index := range config.Domains {
		config.Domains[index].Name = strings.TrimSpace(config.Domains[index].Name)
		if config.Domains[index].SelectedIP != "" {
			if parsed, err := netip.ParseAddr(config.Domains[index].SelectedIP); err == nil && parsed.Is4() {
				config.Domains[index].SelectedIP = parsed.String()
			}
		}
	}
}

// validateDomain 检查域名是否为不含协议和路径的 DNS 名称。
func validateDomain(value string) error {
	if value == "" || len(value) > 253 || strings.TrimSpace(value) != value {
		return errors.New("必须是非空且不带首尾空格的域名")
	}
	if strings.ContainsAny(value, "/:@[]\\") || strings.ContainsAny(value, " \t\r\n") {
		return errors.New("不能包含协议、端口、路径或空白字符")
	}
	if address, err := netip.ParseAddr(value); err == nil && address.IsValid() {
		return errors.New("必须使用域名，不能直接使用 IP 地址")
	}
	labels := strings.Split(value, ".")
	if len(labels) < 2 {
		return errors.New("必须包含至少两个域名标签")
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("域名标签长度或连字符位置无效")
		}
		for _, character := range label {
			if !(unicode.IsLetter(character) || unicode.IsDigit(character) || character == '-') {
				return errors.New("域名只能包含字母、数字、连字符和点")
			}
		}
	}
	return nil
}

// validateIPv4 检查输入是否为合法 IPv4 地址。
func validateIPv4(value string) error {
	address, err := netip.ParseAddr(value)
	if err != nil || !address.Is4() {
		return errors.New("必须是合法 IPv4 地址")
	}
	return nil
}

// validateTestPath 检查测试路径必须是相对目标域名的绝对路径。
func validateTestPath(value string) error {
	if value == "" || value[0] != '/' || strings.ContainsAny(value, "\r\n") {
		return errors.New("必须以 / 开头且不能包含换行")
	}
	return nil
}
