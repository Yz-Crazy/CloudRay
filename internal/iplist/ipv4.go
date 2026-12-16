// 文件职责：获取 IPv4 CIDR 来源、解析网段并生成有界的候选地址。
package iplist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"

	"cloudray/internal/domain"
)

const (
	// DefaultCloudflareIPv4URL 是 Cloudflare 官方 IPv4 地址池地址。
	DefaultCloudflareIPv4URL = "https://www.cloudflare.com/ips-v4"
	// maxCIDRLines 限制远端地址池文本的行数，避免异常响应消耗过多资源。
	maxCIDRLines = 10000
)

// ParseIPv4CIDRs 将文本中的 IPv4 CIDR 逐行解析为网段。
func ParseIPv4CIDRs(text string) ([]netip.Prefix, error) {
	lines := strings.Split(text, "\n")
	if len(lines) > maxCIDRLines {
		return nil, fmt.Errorf("CIDR 行数超过 %d", maxCIDRLines)
	}
	prefixes := make([]netip.Prefix, 0, len(lines))
	for lineNumber, line := range lines {
		value := strings.TrimSpace(line)
		if value == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("第 %d 行不是合法 IPv4 CIDR: %q", lineNumber+1, value)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

// FetchIPv4CIDRs 从指定地址获取并解析官方 IPv4 CIDR 文本。
func FetchIPv4CIDRs(ctx context.Context, client *http.Client, endpoint string) ([]netip.Prefix, error) {
	if endpoint == "" {
		endpoint = DefaultCloudflareIPv4URL
	}
	if client == nil {
		client = http.DefaultClient
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("创建 IPv4 地址池请求: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("获取 IPv4 地址池: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("获取 IPv4 地址池返回 HTTP %d", response.StatusCode)
	}
	limitedBody := io.LimitReader(response.Body, 1024*1024)
	data, err := io.ReadAll(limitedBody)
	if err != nil {
		return nil, fmt.Errorf("读取 IPv4 地址池: %w", err)
	}
	if len(data) == 1024*1024 {
		return nil, errors.New("IPv4 地址池响应超过 1 MiB")
	}
	return ParseIPv4CIDRs(string(data))
}

// GenerateCandidates 按网段和总量上限生成确定顺序的候选地址并去重。
func GenerateCandidates(prefixes []netip.Prefix, maxPerPrefix, maxTotal int) ([]domain.Candidate, error) {
	if maxPerPrefix < 1 || maxTotal < 1 {
		return nil, errors.New("候选生成上限必须大于 0")
	}
	seen := make(map[netip.Addr]struct{})
	candidates := make([]domain.Candidate, 0, min(maxTotal, len(prefixes)*maxPerPrefix))
	for _, prefix := range prefixes {
		if !prefix.IsValid() || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("无效的 IPv4 网段: %s", prefix)
		}
		address := prefix.Masked().Addr()
		generated := 0
		for prefix.Contains(address) && generated < maxPerPrefix && len(candidates) < maxTotal {
			if _, exists := seen[address]; !exists {
				seen[address] = struct{}{}
				candidates = append(candidates, domain.Candidate{IP: address})
			}
			generated++
			next := address.Next()
			if !next.IsValid() {
				break
			}
			address = next
		}
		if len(candidates) >= maxTotal {
			break
		}
	}
	return candidates, nil
}

// MergeCandidates 合并官方和自定义 IPv4 地址，保留首次出现顺序并去重。
func MergeCandidates(official []domain.Candidate, custom []string) ([]domain.Candidate, error) {
	seen := make(map[netip.Addr]struct{}, len(official)+len(custom))
	merged := make([]domain.Candidate, 0, len(official)+len(custom))
	for _, candidate := range official {
		if !candidate.IP.IsValid() || !candidate.IP.Is4() {
			return nil, fmt.Errorf("官方候选不是合法 IPv4 地址: %s", candidate.IP)
		}
		if _, exists := seen[candidate.IP]; exists {
			continue
		}
		seen[candidate.IP] = struct{}{}
		merged = append(merged, candidate)
	}
	for index, value := range custom {
		address, err := netip.ParseAddr(strings.TrimSpace(value))
		if err != nil || !address.Is4() {
			return nil, fmt.Errorf("自定义候选 %d 不是合法 IPv4 地址: %q", index, value)
		}
		if _, exists := seen[address]; exists {
			continue
		}
		seen[address] = struct{}{}
		merged = append(merged, domain.Candidate{IP: address})
	}
	return merged, nil
}

// min 返回两个整数中的较小值。
func min(first, second int) int {
	if first < second {
		return first
	}
	return second
}
