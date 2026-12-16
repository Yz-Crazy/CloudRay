// 文件职责：验证候选汇总、样本门槛、评分淘汰和确定性排名规则。
package scoring

import (
	"net/netip"
	"testing"
	"time"

	"cloudray/internal/domain"
	"cloudray/internal/probe/httpcheck"
)

// TestRankDomainCountsOnlyCompletedAttempts 验证取消样本不计入分母，超时和失败仍计入。
func TestRankDomainCountsOnlyCompletedAttempts(t *testing.T) {
	results := make([]domain.ProbeResult, 0, 11)
	for round := 1; round <= 10; round++ {
		outcome := httpcheck.OutcomeSuccess
		var latency *time.Duration
		if round == 2 {
			outcome = httpcheck.OutcomeTimeout
		} else if round == 3 {
			outcome = httpcheck.OutcomeFailed
		} else {
			latency = duration(time.Duration(round) * time.Millisecond)
		}
		sample := result("a.example", "192.0.2.1", round, outcome, latency)
		if outcome == httpcheck.OutcomeSuccess {
			ttfb := time.Duration(round) * time.Microsecond
			sample.TTFB = &ttfb
		} else {
			sample.Error = outcome + " detail"
		}
		results = append(results, sample)
	}
	results = append(results, result("a.example", "192.0.2.1", 11, httpcheck.OutcomeCanceled, nil))

	got := RankDomain("a.example", results)
	if len(got) != 1 {
		t.Fatalf("候选数=%d, want 1", len(got))
	}
	item := got[0]
	if item.TotalAttempts != 10 || item.Successes != 8 || item.Failures != 2 || item.SuccessRate != 0.8 {
		t.Fatalf("统计不正确: %+v", item)
	}
	if item.ValidSamples != 8 || item.P50 == nil || *item.P50 != 6*time.Millisecond || item.P95 == nil || *item.P95 != 10*time.Millisecond {
		t.Fatalf("有效延迟统计不正确: %+v", item)
	}
	if item.TTFBP50 == nil || *item.TTFBP50 != 6*time.Microsecond || len(item.FailureReasons) != 2 || item.FailureReasons[0].Count != 1 {
		t.Fatalf("TTFB 或失败原因统计不正确: %+v", item)
	}
}

// TestRankDomainMarksPreviewAndAllFailure 验证五次预览及正式全失败候选不可选优。
func TestRankDomainMarksPreviewAndAllFailure(t *testing.T) {
	results := make([]domain.ProbeResult, 0, 15)
	for round := 1; round <= PreviewAttempts; round++ {
		results = append(results, result("a.example", "192.0.2.1", round, httpcheck.OutcomeSuccess, duration(time.Millisecond)))
	}
	for round := 1; round <= MinimumAttempts; round++ {
		results = append(results, result("a.example", "192.0.2.2", round, httpcheck.OutcomeTimeout, nil))
	}
	got := RankDomain("a.example", results)
	if got[0].Status != StatusInsufficient || got[0].Score != 0 {
		t.Fatalf("五次预览应标记样本不足: %+v", got[0])
	}
	if got[1].Status != StatusUnavailable || got[1].SuccessRate != 0 || got[1].Failures != MinimumAttempts {
		t.Fatalf("全失败候选应淘汰: %+v", got[1])
	}
	if len(TopCandidates(got)) != 0 {
		t.Fatal("不合格候选进入正式 Top 10")
	}
}

// TestRankDomainDoesNotInventMissingLatency 验证成功但没有有效耗时的候选不能伪造评分。
func TestRankDomainDoesNotInventMissingLatency(t *testing.T) {
	results := make([]domain.ProbeResult, 0, MinimumAttempts)
	for round := 1; round <= MinimumAttempts; round++ {
		results = append(results, result("a.example", "192.0.2.9", round, httpcheck.OutcomeSuccess, nil))
	}
	got := RankDomain("a.example", results)
	if got[0].Status != StatusInsufficient || got[0].ValidSamples != 0 || got[0].P50 != nil || len(TopCandidates(got)) != 0 {
		t.Fatalf("缺失延迟不应进入排名: %+v", got[0])
	}
}

// TestRankDomainSeparatesDomainsAndBreaksTiesByIP 验证域名隔离及同分排序稳定。
func TestRankDomainSeparatesDomainsAndBreaksTiesByIP(t *testing.T) {
	var results []domain.ProbeResult
	for round := 1; round <= MinimumAttempts; round++ {
		latency := duration(100 * time.Millisecond)
		results = append(results,
			result("a.example", "192.0.2.2", round, httpcheck.OutcomeSuccess, latency),
			result("a.example", "192.0.2.1", round, httpcheck.OutcomeSuccess, latency),
			result("b.example", "192.0.2.3", round, httpcheck.OutcomeSuccess, duration(time.Millisecond)),
		)
	}
	got := RankDomain("a.example", results)
	if len(got) != 2 || got[0].Candidate.IP.String() != "192.0.2.1" || got[1].Candidate.IP.String() != "192.0.2.2" {
		t.Fatalf("同分结果顺序不稳定: %+v", got)
	}
	if len(RankDomain("b.example", results)) != 1 {
		t.Fatal("域名结果被错误混算")
	}
}

// TestTopCandidatesLimitsResults 验证正式候选限制为前十名并跳过无资格候选。
func TestTopCandidatesLimitsResults(t *testing.T) {
	candidates := make([]domain.RankedCandidate, 0, 12)
	for index := 1; index <= 12; index++ {
		candidates = append(candidates, domain.RankedCandidate{Status: StatusRanked, Score: float64(100 - index)})
	}
	candidates[2].Status = StatusInsufficient
	got := TopCandidates(candidates)
	if len(got) != TopLimit || got[2].Score != 96 {
		t.Fatalf("Top 10 过滤结果错误: len=%d 第三名分数=%v", len(got), got[2].Score)
	}
}

// result 构造具有固定域名、IP、轮次和耗时的探测记录。
func result(targetDomain, ip string, round int, outcome string, total *time.Duration) domain.ProbeResult {
	return domain.ProbeResult{
		Candidate: domain.Candidate{IP: netip.MustParseAddr(ip)},
		Domain:    targetDomain,
		Round:     round,
		Outcome:   outcome,
		Total:     total,
	}
}

// duration 返回指向给定耗时的独立指针。
func duration(value time.Duration) *time.Duration { return &value }
