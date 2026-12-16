// 文件职责：定义测速任务参数、进度报告及 TCP 初筛和 HTTPS 多轮探测调度。
package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"cloudray/internal/domain"
	"cloudray/internal/probe/httpcheck"
)

const (
	// maxProbeTasks 限制单次测速规模，避免结果和任务切片无界增长。
	maxProbeTasks = 100000
	// StageTCP 标识 TCP 初筛阶段。
	StageTCP = "tcp"
	// StageHTTPS 标识 HTTPS 多轮探测阶段。
	StageHTTPS = "https"
	// OutcomeTCPReady 标识 TCP 初筛成功。
	OutcomeTCPReady = "tcp_ready"
	// OutcomeTCPFailed 标识 TCP 初筛失败，该候选不会进入 HTTPS 阶段。
	OutcomeTCPFailed = "tcp_failed"
)

// Config 定义一次测速的域名、采样次数和资源限制。
type Config struct {
	Domains      []string      // 本次独立测速的目标域名。
	Attempts     int           // 每个域名和候选 IP 的 HTTPS 采样次数。
	TCPTimeout   time.Duration // TCP 443 初筛超时。
	HTTPSTimeout time.Duration // 单次 HTTPS 请求超时。
	Concurrency  int           // 初筛和 HTTPS 的最大并发任务数。
	TestPath     string        // 请求路径，必须以 / 开头。
}

// Progress 报告当前阶段已完成数量及最近结果。
type Progress struct {
	Stage     string             // 当前阶段为 tcp 或 https。
	Completed int                // 当前阶段已完成任务数。
	Total     int                // 当前阶段总任务数。
	Result    domain.ProbeResult // 最近一次 HTTPS 结果或 TCP 初筛失败结果。
}

// DialContextFunc 定义可注入的 TCP 拨号函数，便于在测试中隔离网络。
type DialContextFunc func(context.Context, string, string) (net.Conn, error)

// Runner 执行指定候选 IP 的 TCP 初筛和 HTTPS 测试。
type Runner struct {
	DialContext DialContextFunc // 自定义拨号实现；为空时使用 net.Dialer。
}

// tcpOutcome 保存单个候选 IP 的 TCP 初筛结果。
type tcpOutcome struct {
	duration  time.Duration // TCP 初筛耗时。
	err       error         // TCP 拨号失败原因。
	valid     bool          // TCP 443 是否连通。
	attempted bool          // 是否实际执行过拨号。
}

// probeTask 保存一个域名、候选 IP 和采样轮次组成的 HTTPS 任务。
type probeTask struct {
	index     int              // 在最终结果切片中的位置。
	candidate domain.Candidate // 本轮探测的候选地址。
	domain    string           // 本轮探测的目标域名。
	round     int              // 采样轮次。
	tcp       time.Duration    // 预筛 TCP 连接耗时。
}

// indexedResult 将异步完成的探测结果映射回稳定的结果位置。
type indexedResult struct {
	index  int                // 最终结果切片中的位置。
	result domain.ProbeResult // 此任务的探测结果。
}

// Run 执行 TCP 初筛和多轮 HTTPS 探测；取消时返回已完成结果及上下文错误。
func (runner Runner) Run(ctx context.Context, candidates []domain.Candidate, config Config, onProgress func(Progress)) ([]domain.ProbeResult, error) {
	if err := validateRun(ctx, candidates, config); err != nil {
		return nil, err
	}
	if runner.DialContext == nil {
		dialer := &net.Dialer{}
		runner.DialContext = dialer.DialContext
	}

	tcpOutcomes := runner.screenCandidates(ctx, candidates, config, onProgress)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	tasks := make([]probeTask, 0)
	results := make([]domain.ProbeResult, 0, len(candidates)*len(config.Domains)*config.Attempts)
	for candidateIndex, candidate := range candidates {
		outcome := tcpOutcomes[candidateIndex]
		if !outcome.valid {
			for _, targetDomain := range config.Domains {
				for round := 1; round <= config.Attempts; round++ {
					result := domain.ProbeResult{
						Candidate: candidate,
						Domain:    targetDomain,
						Round:     round,
						Outcome:   OutcomeTCPFailed,
						TestedAt:  time.Now(),
					}
					if outcome.attempted {
						tcpDuration := outcome.duration
						result.TCP = &tcpDuration
					}
					if outcome.err != nil {
						result.Error = outcome.err.Error()
					}
					results = append(results, result)
				}
			}
			continue
		}
		for _, targetDomain := range config.Domains {
			for round := 1; round <= config.Attempts; round++ {
				tasks = append(tasks, probeTask{
					index: len(results), candidate: candidate, domain: targetDomain,
					round: round, tcp: outcome.duration,
				})
				results = append(results, domain.ProbeResult{})
			}
		}
	}

	runner.runTasks(ctx, tasks, config, results, onProgress)
	if ctx.Err() != nil {
		completed := results[:0]
		for _, result := range results {
			if !result.TestedAt.IsZero() {
				completed = append(completed, result)
			}
		}
		return completed, ctx.Err()
	}
	return results, nil
}

// screenCandidates 对每个候选地址执行一次有界 TCP 443 初筛。
func (runner Runner) screenCandidates(ctx context.Context, candidates []domain.Candidate, config Config, onProgress func(Progress)) []tcpOutcome {
	outcomes := make([]tcpOutcome, len(candidates))
	jobs := make(chan int)
	var workers sync.WaitGroup
	var progressMu sync.Mutex
	completed := 0
	workerCount := min(config.Concurrency, len(candidates))
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for candidateIndex := range jobs {
				outcome := runner.screenTCP(ctx, candidates[candidateIndex], config.TCPTimeout)
				outcomes[candidateIndex] = outcome
				if onProgress != nil && outcome.attempted && ctx.Err() == nil {
					result := domain.ProbeResult{Candidate: candidates[candidateIndex], Outcome: OutcomeTCPReady}
					if !outcome.valid {
						result.Outcome = OutcomeTCPFailed
						if outcome.err != nil {
							result.Error = outcome.err.Error()
						}
					}
					duration := outcome.duration
					result.TCP = &duration
					progressMu.Lock()
					completed++
					onProgress(Progress{Stage: StageTCP, Completed: completed, Total: len(candidates), Result: result})
					progressMu.Unlock()
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for candidateIndex := range candidates {
			select {
			case jobs <- candidateIndex:
			case <-ctx.Done():
				return
			}
		}
	}()
	workers.Wait()
	return outcomes
}

// screenTCP 测量候选 IP 的 TCP 443 连接耗时。
func (runner Runner) screenTCP(ctx context.Context, candidate domain.Candidate, timeout time.Duration) tcpOutcome {
	started := time.Now()
	probeContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	connection, err := runner.DialContext(probeContext, "tcp", net.JoinHostPort(candidate.IP.String(), "443"))
	duration := time.Since(started)
	if err != nil {
		return tcpOutcome{duration: duration, err: err, attempted: true}
	}
	_ = connection.Close()
	return tcpOutcome{duration: duration, valid: true, attempted: true}
}

// runTasks 使用固定大小 worker pool 执行 HTTPS 采样。
func (runner Runner) runTasks(ctx context.Context, tasks []probeTask, config Config, results []domain.ProbeResult, onProgress func(Progress)) {
	jobs := make(chan probeTask)
	completed := make(chan indexedResult, config.Concurrency)
	var workers sync.WaitGroup
	workerCount := min(config.Concurrency, len(tasks))
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for task := range jobs {
				result := httpcheck.Probe(ctx, httpcheck.DialContextFunc(runner.DialContext), task.candidate, task.domain, config.TestPath, task.round, config.HTTPSTimeout)
				tcpDuration := task.tcp
				result.TCP = &tcpDuration
				completed <- indexedResult{index: task.index, result: result}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, task := range tasks {
			select {
			case jobs <- task:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		workers.Wait()
		close(completed)
	}()
	finished := 0
	for item := range completed {
		results[item.index] = item.result
		if item.result.Outcome == httpcheck.OutcomeCanceled {
			continue
		}
		finished++
		if onProgress != nil {
			onProgress(Progress{Stage: StageHTTPS, Completed: finished, Total: len(tasks), Result: item.result})
		}
	}
}

// validateRun 检查探测参数，避免非法地址和无界任务规模。
func validateRun(ctx context.Context, candidates []domain.Candidate, config Config) error {
	if ctx == nil {
		return errors.New("测速 context 不能为空")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(candidates) == 0 || len(config.Domains) == 0 {
		return errors.New("候选 IP 和目标域名均不能为空")
	}
	if config.Attempts != 5 && config.Attempts != 10 && config.Attempts != 20 && config.Attempts != 30 {
		return errors.New("attempts 必须是 5、10、20 或 30")
	}
	if config.TCPTimeout <= 0 || config.HTTPSTimeout <= 0 {
		return errors.New("TCP 和 HTTPS 超时必须大于 0")
	}
	if config.Concurrency < 1 || config.Concurrency > 256 {
		return errors.New("并发数必须在 1 到 256 之间")
	}
	if config.TestPath == "" || config.TestPath[0] != '/' {
		return errors.New("测试路径必须以 / 开头")
	}
	for _, candidate := range candidates {
		if !candidate.IP.IsValid() || !candidate.IP.Is4() {
			return fmt.Errorf("候选地址不是合法 IPv4: %s", candidate.IP)
		}
	}
	for _, targetDomain := range config.Domains {
		if err := validateDomain(targetDomain); err != nil {
			return err
		}
	}
	if len(candidates)*len(config.Domains)*config.Attempts > maxProbeTasks {
		return fmt.Errorf("HTTPS 任务数超过上限 %d", maxProbeTasks)
	}
	return nil
}

// validateDomain 检查域名格式并阻止 URL 中的主机部分注入。
func validateDomain(value string) error {
	if value == "" || len(value) > 253 {
		return fmt.Errorf("无效的目标域名 %q", value)
	}
	labels := strings.Split(value, ".")
	if len(labels) < 2 {
		return fmt.Errorf("无效的目标域名 %q", value)
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("无效的目标域名 %q", value)
		}
		for _, character := range label {
			if !((character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '-') {
				return fmt.Errorf("无效的目标域名 %q", value)
			}
		}
	}
	return nil
}

// SortResults 按域名、地址和轮次稳定排序探测结果。
func SortResults(results []domain.ProbeResult) {
	sort.SliceStable(results, func(first, second int) bool {
		if results[first].Domain != results[second].Domain {
			return results[first].Domain < results[second].Domain
		}
		if results[first].Candidate.IP != results[second].Candidate.IP {
			return results[first].Candidate.IP.Less(results[second].Candidate.IP)
		}
		return results[first].Round < results[second].Round
	})
}

// min 返回两个整数中的较小值。
func min(first, second int) int {
	if first < second {
		return first
	}
	return second
}
