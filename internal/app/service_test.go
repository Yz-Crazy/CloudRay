// 文件职责：验证应用服务的配置隔离、选择持久化和输入错误处理。
package app

import (
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"cloudray/internal/config"
	"cloudray/internal/domain"
	"cloudray/internal/probe/httpcheck"
)

// TestSelectIPPersistsWithoutLeakingConfigSlices 验证选择落盘且配置副本不泄漏内部切片。
func TestSelectIPPersistsWithoutLeakingConfigSlices(t *testing.T) {
	path := filepath.Join(t.TempDir(), config.ConfigFileName)
	initial := config.Default()
	initial.Domains = []config.DomainConfig{{Name: "workers.example.test"}}
	if err := config.Save(path, initial); err != nil {
		t.Fatalf("保存测试配置: %v", err)
	}
	service, err := NewService(path, initial)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	copy := service.Config()
	copy.Domains[0].Name = "changed.example.test"
	if service.Config().Domains[0].Name != "workers.example.test" {
		t.Fatal("Config() 返回的切片修改泄漏到服务状态")
	}
	if err := service.SelectIP("workers.example.test", netip.MustParseAddr("192.0.2.9")); err != nil {
		t.Fatalf("SelectIP() error = %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("读取已保存配置: %v", err)
	}
	if loaded.Domains[0].SelectedIP != "192.0.2.9" {
		t.Fatalf("持久化选择 = %q", loaded.Domains[0].SelectedIP)
	}
}

// TestRankingsForResultsUpdatesPerDomainIndependently 验证实时排名隔离域名并保留用户选择。
func TestRankingsForResultsUpdatesPerDomainIndependently(t *testing.T) {
	settings := config.Default()
	settings.Domains = []config.DomainConfig{
		{Name: "a.example.test", SelectedIP: "192.0.2.10"},
		{Name: "b.example.test"},
	}
	latency := 20 * time.Millisecond
	results := []domain.ProbeResult{{
		Candidate: domain.Candidate{IP: netip.MustParseAddr("192.0.2.10")},
		Domain:    "a.example.test", Round: 1, Outcome: httpcheck.OutcomeSuccess,
		Total: &latency,
	}}
	rankings := rankingsForResults(settings, results)
	if len(rankings) != 2 || rankings[0].Domain != "a.example.test" || rankings[1].Domain != "b.example.test" {
		t.Fatalf("域名排名 = %+v", rankings)
	}
	if rankings[0].SelectedIP != "192.0.2.10" || len(rankings[0].Candidates) != 1 || len(rankings[1].Candidates) != 0 {
		t.Fatalf("实时排名未隔离或选择丢失: %+v", rankings)
	}
}

// TestSelectIPRejectsInvalidAndUnknownValues 验证非法地址和未配置域名不会改变配置。
func TestSelectIPRejectsInvalidAndUnknownValues(t *testing.T) {
	initial := config.Default()
	initial.Domains = []config.DomainConfig{{Name: "workers.example.test"}}
	service, err := NewService(filepath.Join(t.TempDir(), config.ConfigFileName), initial)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	if err := service.SelectIP("workers.example.test", netip.MustParseAddr("2001:db8::1")); err == nil {
		t.Fatal("SelectIP() 接受了 IPv6")
	}
	if err := service.SelectIP("unknown.example.test", netip.MustParseAddr("192.0.2.1")); err == nil {
		t.Fatal("SelectIP() 接受了未配置域名")
	}
	if service.Config().Domains[0].SelectedIP != "" {
		t.Fatal("拒绝非法选择后配置发生变化")
	}
}
