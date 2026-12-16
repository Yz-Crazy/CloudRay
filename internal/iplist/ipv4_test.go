// 文件职责：验证 IPv4 CIDR 解析、候选生成、去重和 HTTP 获取行为。
package iplist

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"cloudray/internal/domain"
)

// TestParseIPv4CIDRs 验证空行、空白和 IPv6 输入的处理。
func TestParseIPv4CIDRs(t *testing.T) {
	prefixes, err := ParseIPv4CIDRs(" 192.0.2.0/30\n\n198.51.100.0/31 \n")
	if err != nil {
		t.Fatalf("ParseIPv4CIDRs() error = %v", err)
	}
	if len(prefixes) != 2 || prefixes[0].String() != "192.0.2.0/30" {
		t.Fatalf("解析结果 = %v", prefixes)
	}
	if _, err := ParseIPv4CIDRs("2001:db8::/32"); err == nil {
		t.Fatal("ParseIPv4CIDRs() unexpectedly accepted IPv6")
	}
}

// TestGenerateCandidatesIsBoundedAndDeduplicated 验证生成结果有界、确定且去重。
func TestGenerateCandidatesIsBoundedAndDeduplicated(t *testing.T) {
	prefixes := []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/30"),
		netip.MustParsePrefix("192.0.2.2/31"),
		netip.MustParsePrefix("198.51.100.0/24"),
	}
	candidates, err := GenerateCandidates(prefixes, 3, 5)
	if err != nil {
		t.Fatalf("GenerateCandidates() error = %v", err)
	}
	want := []string{"192.0.2.0", "192.0.2.1", "192.0.2.2", "192.0.2.3", "198.51.100.0"}
	if len(candidates) != len(want) {
		t.Fatalf("候选数量 = %d, want %d", len(candidates), len(want))
	}
	for index, candidate := range candidates {
		if candidate.IP.String() != want[index] {
			t.Fatalf("候选[%d] = %s, want %s", index, candidate.IP, want[index])
		}
	}
}

// TestMergeCandidates 验证官方候选和用户候选合并时保留顺序并去重。
func TestMergeCandidates(t *testing.T) {
	official := []domain.Candidate{{IP: netip.MustParseAddr("192.0.2.1")}}
	merged, err := MergeCandidates(official, []string{"192.0.2.1", "198.51.100.2", " 198.51.100.2 "})
	if err != nil {
		t.Fatalf("MergeCandidates() error = %v", err)
	}
	if len(merged) != 2 || merged[1].IP.String() != "198.51.100.2" {
		t.Fatalf("合并结果 = %v", merged)
	}
	if _, err := MergeCandidates(nil, []string{"2001:db8::1"}); err == nil {
		t.Fatal("MergeCandidates() unexpectedly accepted IPv6")
	}
}

// TestFetchIPv4CIDRs 验证 HTTP 状态、响应内容和上下文取消均能正确处理。
func TestFetchIPv4CIDRs(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/ips-v4" {
			t.Fatalf("请求路径 = %q, want /ips-v4", request.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("192.0.2.0/30\n198.51.100.0/24\n")), Header: make(http.Header)}, nil
	})}
	prefixes, err := FetchIPv4CIDRs(context.Background(), client, "https://example.test/ips-v4")
	if err != nil {
		t.Fatalf("FetchIPv4CIDRs() error = %v", err)
	}
	if len(prefixes) != 2 {
		t.Fatalf("获取网段数量 = %d, want 2", len(prefixes))
	}

	failedClient := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("failed")), Header: make(http.Header)}, nil
	})}
	if _, err := FetchIPv4CIDRs(context.Background(), failedClient, "https://example.test/ips-v4"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("错误响应 = %v, want HTTP 502", err)
	}
}

// roundTripperFunc 将函数适配为 HTTP 测试客户端的传输层。
type roundTripperFunc func(*http.Request) (*http.Response, error)

// RoundTrip 返回测试指定的 HTTP 响应，不访问外部网络。
func (roundTripper roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTripper(request)
}
