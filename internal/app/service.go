// 文件职责：编排配置、官方候选池、测速和排名用例，不依赖桌面界面。
package app

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"cloudray/internal/config"
	"cloudray/internal/domain"
	"cloudray/internal/iplist"
	"cloudray/internal/probe"
	"cloudray/internal/scoring"
)

const (
	// officialCandidatesPerPrefix 限制每个官方网段展开的地址数。
	officialCandidatesPerPrefix = 3
	// maximumOfficialCandidates 限制官方地址池生成的候选总数。
	maximumOfficialCandidates = 30
)

// DomainRanking 包含一个域名的独立排名和当前已保存选择。
type DomainRanking struct {
	Domain     string                   // 结果所属域名。
	Candidates []domain.RankedCandidate // 按评分排序的候选（含预览及淘汰项）。
	SelectedIP string                   // 当前持久化选择，未选择时为空。
}

// Service 编排测速用例并负责配置文件的安全保存。
type Service struct {
	configPath string        // 配置 JSON 文件路径。
	mu         sync.RWMutex  // 防止界面操作同时覆盖配置变更。
	config     config.Config // 当前已校验配置。
}

// NewService 创建使用已加载配置的应用服务。
func NewService(configPath string, initial config.Config) (*Service, error) {
	if configPath == "" {
		return nil, errors.New("配置文件路径不能为空")
	}
	if err := initial.Validate(); err != nil {
		return nil, fmt.Errorf("应用配置无效: %w", err)
	}
	return &Service{configPath: configPath, config: cloneConfig(initial)}, nil
}

// Config 返回当前配置副本，避免调用方修改服务内部状态。
func (service *Service) Config() config.Config {
	service.mu.RLock()
	defer service.mu.RUnlock()
	return cloneConfig(service.config)
}

// SaveConfig 校验并持久化界面提交的完整配置。
func (service *Service) SaveConfig(updated config.Config) error {
	if err := updated.Validate(); err != nil {
		return err
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if err := config.Save(service.configPath, updated); err != nil {
		return err
	}
	service.config = cloneConfig(updated)
	return nil
}

// SelectIP 持久化用户为一个已配置域名选择的候选 IPv4。
func (service *Service) SelectIP(targetDomain string, ip netip.Addr) error {
	if !ip.IsValid() || !ip.Is4() {
		return errors.New("所选地址必须是有效 IPv4")
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	updated := cloneConfig(service.config)
	found := false
	for index := range updated.Domains {
		if updated.Domains[index].Name == targetDomain {
			updated.Domains[index].SelectedIP = ip.String()
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("配置中不存在域名 %q", targetDomain)
	}
	if err := config.Save(service.configPath, updated); err != nil {
		return err
	}
	service.config = updated
	return nil
}

// RunTests 获取官方 IPv4 候选、执行测速并为每个域名计算独立排名。
func (service *Service) RunTests(ctx context.Context, onProgress func(probe.Progress)) ([]DomainRanking, error) {
	return service.RunTestsWithUpdates(ctx, func(update probe.Progress, _ []DomainRanking) {
		if onProgress != nil {
			onProgress(update)
		}
	})
}

// RunTestsWithUpdates 在每个实际完成的 HTTPS 样本后发送当前排名快照。
func (service *Service) RunTestsWithUpdates(ctx context.Context, onUpdate func(probe.Progress, []DomainRanking)) ([]DomainRanking, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	settings := service.Config()
	if len(settings.Domains) == 0 {
		return nil, errors.New("请先添加至少一个 Workers 自定义域名")
	}
	prefixes, err := iplist.FetchIPv4CIDRs(ctx, nil, iplist.DefaultCloudflareIPv4URL)
	if err != nil {
		return nil, err
	}
	official, err := iplist.GenerateCandidates(prefixes, officialCandidatesPerPrefix, maximumOfficialCandidates)
	if err != nil {
		return nil, err
	}
	candidates, err := iplist.MergeCandidates(official, settings.Candidates)
	if err != nil {
		return nil, err
	}
	targetDomains := make([]string, len(settings.Domains))
	for index, targetDomain := range settings.Domains {
		targetDomains[index] = targetDomain.Name
	}
	resultsSoFar := make([]domain.ProbeResult, 0, len(candidates)*len(settings.Domains)*settings.Attempts)
	results, err := (probe.Runner{}).Run(ctx, candidates, probe.Config{
		Domains:      targetDomains,
		Attempts:     settings.Attempts,
		TCPTimeout:   time.Duration(settings.TCPTimeoutMS) * time.Millisecond,
		HTTPSTimeout: time.Duration(settings.HTTPSTimeoutMS) * time.Millisecond,
		Concurrency:  settings.Concurrency,
		TestPath:     settings.TestPath,
	}, func(update probe.Progress) {
		if update.Stage == probe.StageHTTPS {
			resultsSoFar = append(resultsSoFar, update.Result)
		}
		if onUpdate != nil {
			onUpdate(update, rankingsForResults(settings, resultsSoFar))
		}
	})
	if err != nil {
		return nil, err
	}
	rankings := make([]DomainRanking, 0, len(settings.Domains))
	for _, targetDomain := range settings.Domains {
		candidates := scoring.RankDomain(targetDomain.Name, results)
		selectedIP := ""
		for _, currentDomain := range service.Config().Domains {
			if currentDomain.Name == targetDomain.Name {
				selectedIP = currentDomain.SelectedIP
				break
			}
		}
		if selectedIP == "" {
			best := scoring.TopCandidates(candidates)
			if len(best) > 0 {
				selectedIP = best[0].Candidate.IP.String()
				if err := service.SelectIP(targetDomain.Name, best[0].Candidate.IP); err != nil {
					return nil, fmt.Errorf("保存 %s 的默认最佳 IP: %w", targetDomain.Name, err)
				}
			}
		}
		rankings = append(rankings, DomainRanking{Domain: targetDomain.Name, Candidates: candidates, SelectedIP: selectedIP})
	}
	return rankings, nil
}

// rankingsForResults 为每个域名基于当前已完成样本生成独立排名。
func rankingsForResults(settings config.Config, results []domain.ProbeResult) []DomainRanking {
	rankings := make([]DomainRanking, 0, len(settings.Domains))
	for _, targetDomain := range settings.Domains {
		rankings = append(rankings, DomainRanking{
			Domain: targetDomain.Name, Candidates: scoring.RankDomain(targetDomain.Name, results),
			SelectedIP: targetDomain.SelectedIP,
		})
	}
	return rankings
}

// cloneConfig 复制切片字段，隔离应用服务持有的可变配置状态。
func cloneConfig(source config.Config) config.Config {
	result := source
	result.Domains = append([]config.DomainConfig(nil), source.Domains...)
	result.Candidates = append([]string(nil), source.Candidates...)
	return result
}
