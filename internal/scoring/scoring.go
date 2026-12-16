// 文件职责：按域名汇总探测结果，应用确定性的淘汰、统计和排名规则。
package scoring

import (
	"math"
	"net/netip"
	"sort"
	"time"

	"cloudray/internal/domain"
	"cloudray/internal/probe/httpcheck"
)

const (
	// MinimumAttempts 是候选进入正式排名所需的已完成测试记录数。
	MinimumAttempts = 10
	// PreviewAttempts 是快速预览模式的采样记录数。
	PreviewAttempts = 5
	// TopLimit 限制每个域名展示的正式排名数量。
	TopLimit = 10
	// maximumLatency 是延迟评分的归一化上限，超出该值的延迟得零分。
	maximumLatency = 10 * time.Second
	// maximumJitter 是稳定性评分的归一化上限，超出该值的抖动得零分。
	maximumJitter = 5 * time.Second
)

const (
	// StatusRanked 表示候选达到样本要求且至少有一次成功请求。
	StatusRanked = "ranked"
	// StatusInsufficient 表示候选样本不足，不能进入正式排名或自动选优。
	StatusInsufficient = "insufficient_samples"
	// StatusUnavailable 表示正式样本中没有任何成功请求。
	StatusUnavailable = "unavailable"
)

// RankDomain 仅汇总指定域名的结果，其他域名的数据不会参与统计。
func RankDomain(targetDomain string, results []domain.ProbeResult) []domain.RankedCandidate {
	groups := make(map[netip.Addr][]domain.ProbeResult)
	for _, result := range results {
		if result.Domain != targetDomain || !result.Candidate.IP.IsValid() || !result.Candidate.IP.Is4() {
			continue
		}
		groups[result.Candidate.IP] = append(groups[result.Candidate.IP], result)
	}

	ranked := make([]domain.RankedCandidate, 0, len(groups))
	for ip, samples := range groups {
		ranked = append(ranked, summarize(ip, samples))
	}
	sort.Slice(ranked, func(left, right int) bool {
		first, second := ranked[left], ranked[right]
		if first.Status != second.Status {
			return first.Status == StatusRanked
		}
		if first.Score != second.Score {
			return first.Score > second.Score
		}
		return first.Candidate.IP.Less(second.Candidate.IP)
	})
	return ranked
}

// TopCandidates 只返回正式合格候选中的前十名。
func TopCandidates(ranked []domain.RankedCandidate) []domain.RankedCandidate {
	top := make([]domain.RankedCandidate, 0, TopLimit)
	for _, candidate := range ranked {
		if candidate.Status != StatusRanked {
			continue
		}
		if len(top) == TopLimit {
			break
		}
		top = append(top, candidate)
	}
	return top
}

// summarize 汇总同一候选的已结束请求，并按轮次计算有效延迟及抖动。
func summarize(ip netip.Addr, samples []domain.ProbeResult) domain.RankedCandidate {
	item := domain.RankedCandidate{Candidate: domain.Candidate{IP: ip}}
	latencies := make([]time.Duration, 0, len(samples))
	ttfbSamples := make([]time.Duration, 0, len(samples))
	failureCounts := make(map[string]int)
	ordered := append([]domain.ProbeResult(nil), samples...)
	sort.SliceStable(ordered, func(left, right int) bool { return ordered[left].Round < ordered[right].Round })
	for _, sample := range ordered {
		if sample.Outcome == httpcheck.OutcomeCanceled {
			continue
		}
		item.TotalAttempts++
		if sample.Outcome == httpcheck.OutcomeSuccess {
			item.Successes++
			if sample.Total != nil && *sample.Total >= 0 {
				latencies = append(latencies, *sample.Total)
			}
			if sample.TTFB != nil && *sample.TTFB >= 0 {
				ttfbSamples = append(ttfbSamples, *sample.TTFB)
			}
		} else {
			item.Failures++
			reason := sample.Error
			if reason == "" {
				reason = sample.Outcome
			}
			failureCounts[reason]++
		}
	}
	if item.TotalAttempts > 0 {
		item.SuccessRate = float64(item.Successes) / float64(item.TotalAttempts)
	}
	item.ValidSamples = len(latencies)
	if len(latencies) > 0 {
		p50, p95 := percentile(latencies, 0.50), percentile(latencies, 0.95)
		jitter := meanAbsoluteDifference(latencies)
		item.P50, item.P95, item.Jitter = &p50, &p95, &jitter
	}
	if len(ttfbSamples) > 0 {
		ttfbMedian := percentile(ttfbSamples, 0.50)
		item.TTFBP50 = &ttfbMedian
	}
	for reason, count := range failureCounts {
		item.FailureReasons = append(item.FailureReasons, domain.FailureReason{Reason: reason, Count: count})
	}
	sort.Slice(item.FailureReasons, func(left, right int) bool {
		first, second := item.FailureReasons[left], item.FailureReasons[right]
		if first.Count != second.Count {
			return first.Count > second.Count
		}
		return first.Reason < second.Reason
	})
	if item.TotalAttempts < MinimumAttempts {
		item.Status = StatusInsufficient
		return item
	}
	if item.Successes == 0 {
		item.Status = StatusUnavailable
		return item
	}
	if item.ValidSamples == 0 {
		item.Status = StatusInsufficient
		return item
	}
	item.Status = StatusRanked
	item.Score = score(item.SuccessRate, item.P95, item.Jitter)
	return item
}

// percentile 返回排序后最近秩法的分位数，缺失数据不会补零。
func percentile(values []time.Duration, quantile float64) time.Duration {
	sorted := append([]time.Duration(nil), values...)
	sort.Slice(sorted, func(left, right int) bool { return sorted[left] < sorted[right] })
	index := int(math.Ceil(quantile*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	return sorted[index]
}

// meanAbsoluteDifference 计算按采样轮次排列的相邻有效延迟平均绝对差。
func meanAbsoluteDifference(values []time.Duration) time.Duration {
	if len(values) < 2 {
		return 0
	}
	var total time.Duration
	for index := 1; index < len(values); index++ {
		difference := values[index] - values[index-1]
		if difference < 0 {
			difference = -difference
		}
		total += difference
	}
	return total / time.Duration(len(values)-1)
}

// score 按成功率 60%、P95 延迟 25%、抖动 15% 计算 0 到 100 分。
func score(successRate float64, p95, jitter *time.Duration) float64 {
	latencyScore := 0.0
	if p95 != nil && *p95 < maximumLatency {
		latencyScore = 25 * (1 - float64(*p95)/float64(maximumLatency))
	}
	stabilityScore := 0.0
	if jitter != nil && *jitter < maximumJitter {
		stabilityScore = 15 * (1 - float64(*jitter)/float64(maximumJitter))
	}
	return math.Round((60*successRate+latencyScore+stabilityScore)*100) / 100
}
