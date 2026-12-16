// 文件职责：验证探测调度的输入约束、TCP 初筛失败记录和取消行为。
package probe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"cloudray/internal/domain"
)

// TestRunRecordsTCPFailures 验证 TCP 初筛失败会生成每轮明确失败结果且不继续 HTTPS。
func TestRunRecordsTCPFailures(t *testing.T) {
	dialCalls := 0
	runner := Runner{DialContext: func(context.Context, string, string) (net.Conn, error) {
		dialCalls++
		return nil, errors.New("connection refused")
	}}
	config := testConfig()
	results, err := runner.Run(context.Background(), []domain.Candidate{{IP: netip.MustParseAddr("192.0.2.5")}}, config, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if dialCalls != 1 || len(results) != config.Attempts {
		t.Fatalf("拨号次数=%d 结果数量=%d", dialCalls, len(results))
	}
	for index, result := range results {
		if result.Outcome != OutcomeTCPFailed || result.Round != index+1 || result.Error == "" || result.TCP == nil {
			t.Fatalf("失败样本[%d] = %+v", index, result)
		}
	}
}

// TestTCPProgressArrivesAsEachDialFinishes 验证 TCP 进度不等待整批 worker 结束。
func TestTCPProgressArrivesAsEachDialFinishes(t *testing.T) {
	var mu sync.Mutex
	updates := 0
	secondDialSawFirstUpdate := false
	runner := Runner{DialContext: func(context.Context, string, string) (net.Conn, error) {
		mu.Lock()
		if updates > 0 {
			secondDialSawFirstUpdate = true
		}
		mu.Unlock()
		return nil, errors.New("connection refused")
	}}
	candidates := []domain.Candidate{
		{IP: netip.MustParseAddr("192.0.2.5")},
		{IP: netip.MustParseAddr("192.0.2.6")},
	}
	var completed []int
	_, err := runner.Run(context.Background(), candidates, testConfig(), func(update Progress) {
		if update.Stage != StageTCP {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		updates++
		completed = append(completed, update.Completed)
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !secondDialSawFirstUpdate || len(completed) != 2 || completed[0] != 1 || completed[1] != 2 {
		t.Fatalf("TCP 进度未逐次回调: seen=%v completed=%v", secondDialSawFirstUpdate, completed)
	}
}

// TestRunRejectsTaskOverflow 验证大规模组合在创建任务前被拒绝。
func TestRunRejectsTaskOverflow(t *testing.T) {
	config := testConfig()
	config.Domains = make([]string, 100)
	candidates := make([]domain.Candidate, 1000)
	for index := range candidates {
		candidates[index].IP = netip.AddrFrom4([4]byte{192, 0, byte(index / 256), byte(index % 256)})
	}
	if _, err := (Runner{}).Run(context.Background(), candidates, config, nil); err == nil {
		t.Fatal("Run() unexpectedly accepted excessive task count")
	}
}

// TestRunReturnsCancellation 验证已经取消的任务不会启动网络拨号。
func TestRunReturnsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dialCalled := false
	runner := Runner{DialContext: func(context.Context, string, string) (net.Conn, error) {
		dialCalled = true
		return nil, errors.New("unexpected dial")
	}}
	if _, err := runner.Run(ctx, []domain.Candidate{{IP: netip.MustParseAddr("192.0.2.5")}}, testConfig(), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
	if dialCalled {
		t.Fatal("已取消任务仍调用了拨号器")
	}
}

// testConfig 返回适合单元测试的合法测速参数。
func testConfig() Config {
	return Config{
		Domains:      []string{"workers.example.test"},
		Attempts:     5,
		TCPTimeout:   time.Second,
		HTTPSTimeout: time.Second,
		Concurrency:  2,
		TestPath:     "/",
	}
}
