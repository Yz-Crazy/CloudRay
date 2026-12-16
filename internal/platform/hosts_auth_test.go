// 文件职责：验证 Hosts 授权请求中的快照哈希和映射字段校验。
package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"testing"

	"cloudray/internal/domain"
)

// TestMatchesHash 检查正确摘要可匹配，格式错误或内容不同时拒绝。
func TestMatchesHash(t *testing.T) {
	contentHash := sha256.Sum256([]byte("hosts snapshot"))
	encodedHash := hex.EncodeToString(contentHash[:])
	if !matchesHash(contentHash, encodedHash) {
		t.Fatal("有效的 Hosts 快照哈希未匹配")
	}
	if matchesHash(contentHash, "not-a-hash") {
		t.Fatal("错误格式的哈希不应匹配")
	}
	changedHash := sha256.Sum256([]byte("changed snapshot"))
	if matchesHash(changedHash, encodedHash) {
		t.Fatal("不同 Hosts 内容不应匹配原哈希")
	}
}

// TestValidateHelperMapping 拒绝空域名、IPv6 和无效地址映射。
func TestValidateHelperMapping(t *testing.T) {
	tests := []struct {
		name    string
		mapping domain.HostMapping
		valid   bool
	}{
		{name: "有效 IPv4", mapping: domain.HostMapping{Domain: "workers.example.com", IP: netip.MustParseAddr("192.0.2.1")}, valid: true},
		{name: "空域名", mapping: domain.HostMapping{IP: netip.MustParseAddr("192.0.2.1")}},
		{name: "IPv6", mapping: domain.HostMapping{Domain: "workers.example.com", IP: netip.MustParseAddr("2001:db8::1")}},
		{name: "无效地址", mapping: domain.HostMapping{Domain: "workers.example.com"}},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			err := validateHelperMapping(testCase.mapping)
			if (err == nil) != testCase.valid {
				t.Fatalf("校验结果错误：valid=%t，err=%v", testCase.valid, err)
			}
		})
	}
}
