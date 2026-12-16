// 文件职责：定义不依赖网络、文件和界面的 CloudRay 领域数据。
package domain

import (
	"net/netip"
	"time"
)

// Candidate 表示一个待测的 IPv4 候选地址。
type Candidate struct {
	IP netip.Addr // 待测 IP 地址。
}

// ProbeResult 记录一个域名与候选 IP 的单次 HTTPS 探测结果。
type ProbeResult struct {
	Candidate  Candidate      // 本次连接使用的候选 IP。
	Domain     string         // 请求、证书校验和 TLS SNI 使用的原始域名。
	Round      int            // 本次采样轮次，从 1 开始。
	Outcome    string         // 成功、失败、超时或取消等结果类型。
	TCP        *time.Duration // TCP 连接耗时，未采集时为 nil。
	TLS        *time.Duration // TLS 握手耗时，未采集时为 nil。
	TTFB       *time.Duration // 首字节耗时，未采集时为 nil。
	Total      *time.Duration // 总耗时，未完成或未采集时为 nil。
	StatusCode *int           // HTTP 状态码，无响应时为 nil。
	CFRay      string         // 服务端返回的 CF-Ray，无返回时为空。
	Colo       string         // 服务端返回的边缘节点标识，无返回时为空。
	Error      string         // 失败原因，成功时为空。
	TestedAt   time.Time      // 本次探测完成或结束的时间。
}

// RankedCandidate 保存单个域名下一个候选 IP 的统计和评分。
type RankedCandidate struct {
	Candidate      Candidate       // 此条统计对应的候选 IP。
	Score          float64         // 通过淘汰规则后的可解释评分。
	Successes      int             // 成功次数。
	Failures       int             // 失败次数，包含超时，不包含取消。
	TotalAttempts  int             // 已完成尝试数，作为成功率分母。
	SuccessRate    float64         // 成功率，范围为 0 到 1。
	ValidSamples   int             // 具有有效延迟数据的样本数。
	P50            *time.Duration  // 延迟中位数，无有效样本时为 nil。
	P95            *time.Duration  // 延迟 P95，无有效样本时为 nil。
	TTFBP50        *time.Duration  // 首字节耗时中位数，无有效样本时为 nil。
	Jitter         *time.Duration  // 相邻有效延迟样本的平均绝对差，无数据时为 nil。
	FailureReasons []FailureReason // 按出现次数降序排列的失败原因统计。
	Status         string          // 可排名、不可用或样本不足。
}

// FailureReason 汇总候选测试中的一种失败原因。
type FailureReason struct {
	Reason string // 探测错误信息；没有详细错误时使用结果类型。
	Count  int    // 此原因出现的次数。
}

// HostMapping 表示一个域名要写入 Hosts 的唯一地址映射。
type HostMapping struct {
	Domain string     // 用户配置的 Workers 自定义域名。
	IP     netip.Addr // 已确认要应用的候选 IP。
}
