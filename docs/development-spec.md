# CloudRay 开发规格与实施计划

本文是项目实施指南，以 [AGENTS.md](AGENTS.md) 为实施和验收基线。所有项目自编代码须有中文注释，具体要求见该文件的“中文注释”一节。

## 项目目标

使用 Go 和 Fyne 开发跨平台桌面工具，针对当前电脑所在网络，测试 Cloudflare IP 到用户 Workers 自定义域名的访问质量并排名。用户可查看测速结果、选择候选 IP，并管理 Hosts 配置的备份、应用和恢复。

目标平台：

- macOS Intel（`darwin/amd64`）
- macOS Apple Silicon（`darwin/arm64`）
- Windows x64（`windows/amd64`）
- Windows ARM64（`windows/arm64`）

排名只代表当前网络、配置和测试时间下的结果，不保证不同网络或时段的访问效果相同。

## 核心行为

1. 获取 Cloudflare 官方 IPv4 CIDR，生成候选 IP，与用户自定义候选合并去重，并加载 Workers 自定义域名和测速参数。
2. 先做 TCP 443 初筛，再对通过初筛的候选发起 HTTPS 多轮探测，记录阶段耗时和失败原因。
3. 每个域名独立统计和展示正式 Top 10，并默认选择各自排名第一的可用 IP。
4. 用户可以为各域名选择排名第二及之后的可用候选 IP；测速刷新不得静默覆盖用户的手动选择。
5. 用户确认后，先备份系统 Hosts 文件，再应用所选映射；支持恢复备份。

### 安全与正确性约束

- HTTPS 测试必须连接到指定候选 IP，同时保留自定义域名作为 TLS SNI、证书校验名和 HTTP `Host`。
- 不得通过忽略 TLS 证书错误来让测速“成功”。
- Hosts 只修改 CloudRay 自己的标记区块，不能删除或重写用户管理的其他内容。
- 应用前必须确认备份成功；写入失败时保留原文件。
- 仅在应用或恢复 Hosts 确需写权限时请求管理员授权，不以管理员身份运行整个 GUI。
- 不执行拼接用户输入的 shell 命令；所有输入均需校验。
- 默认仅处理用户配置的 Workers 自定义域名，不擅自写入通用 Cloudflare 域名。

## 目录结构

```text
cloudray/
├── main.go                  # 桌面程序入口
├── AGENTS.md
├── internal/
│   ├── app/                 # 依赖组装、应用生命周期
│   ├── domain/              # Candidate、ProbeResult、排名和 Hosts 模型
│   ├── config/              # 配置加载、校验、持久化和迁移
│   ├── iplist/              # 官方 IPv4 CIDR 和自定义候选 IP
│   ├── probe/               # 测速调度、并发控制、取消
│   │   └── httpcheck/       # 固定候选 IP 的 HTTPS 探测器
│   ├── scoring/             # 统计、评分、排序
│   ├── hosts/               # Hosts 解析、备份、应用、恢复
│   ├── platform/            # macOS / Windows 路径及授权适配
│   ├── storage/             # 测速历史和备份元数据
├── ui/                      # Fyne 页面、对话框及 UI 状态
├── assets/                  # 图标和默认配置模板
├── scripts/build/           # 打包脚本及平台资源
├── .github/workflows/       # 测试与发布流水线
├── go.mod
├── Makefile
└── README.md
```

依赖方向：`ui → app → 业务模块 → 必要的底层适配`。`app` 编排 `iplist`、`probe`、`scoring`、`hosts`、`config` 和 `storage`。业务模块不得依赖 Fyne；UI 通过简单回调接收进度与结果。目录随实际代码规模逐步创建。

## 核心模型与接口草案

```go
// Package domain 定义不依赖网络、文件或界面的业务数据。
package domain

// Candidate 表示一个待测地址。
type Candidate struct {
	IP netip.Addr // 待测 IP 地址。
}

// ProbeResult 记录一个域名与 IP 配对的一次 HTTPS 尝试。
type ProbeResult struct {
	Candidate  Candidate      // 本次连接的候选 IP。
	Domain     string         // 请求与证书校验使用的原始域名。
	Round      int            // 本次采样轮次。
	Outcome    string         // 成功、失败、超时或取消。
	TCP        *time.Duration // TCP 连接耗时；未采集时为 nil。
	TLS        *time.Duration // TLS 握手耗时；未采集时为 nil。
	TTFB       *time.Duration // 首字节耗时；未采集时为 nil。
	Total      time.Duration  // 本次尝试的总耗时。
	StatusCode *int           // HTTP 状态码；无响应时为 nil。
	CFRay      string         // 服务端返回的 CF-Ray；没有时为空。
	Colo       string         // 可取得的边缘节点标识；没有时为空。
	Error      string         // 失败原因；成功时为空。
	TestedAt   time.Time      // 测试时间。
}

// RankedCandidate 保存单个域名下某个候选的统计和评分。
type RankedCandidate struct {
	Candidate     Candidate      // 此条统计对应的 IP。
	Score         float64        // 通过淘汰规则后的评分。
	Successes     int            // 成功次数。
	Failures      int            // 失败次数，包含超时，不含取消。
	TotalAttempts int            // 完成的尝试数，作为成功率分母。
	ValidSamples  int            // 用于延迟统计的有效样本数。
	P50           *time.Duration // 延迟中位数；缺少有效样本时为 nil。
	P95           *time.Duration // 延迟 P95；缺少有效样本时为 nil。
	Status        string         // 可排名、不可用或样本不足。
}

// HostMapping 表示一个域名要写入 Hosts 的唯一地址。
type HostMapping struct {
	Domain string     // 用户配置的 Workers 自定义域名。
	IP     netip.Addr // 该域名已确认的候选 IP。
}
```

```go
// Package probe 执行有界、可取消的网络测速。
package probe

// Config 定义一次测速的目标和资源上限。
type Config struct {
	Domains      []string      // 本次要独立测量的域名列表。
	Attempts     int           // 每个域名与候选 IP 配对的采样次数。
	TCPTimeout   time.Duration // TCP 初筛的单次超时。
	HTTPSTimeout time.Duration // HTTPS 探测的单次超时。
	Concurrency  int           // 同时运行的任务上限。
	TestPath     string        // 目标域名下的测试路径。
}

// Progress 向调用方报告当前测速进度。
type Progress struct {
	Completed int                // 已完成的调度任务数。
	Total     int                // 本阶段的任务总数。
	Result    domain.ProbeResult // 最近一次 HTTPS 尝试结果。
}

// Runner 定义应用层可调用的测速入口。
type Runner interface {
	// Run 执行 TCP 初筛及 HTTPS 探测，并通过回调报告进度。
	Run(
		ctx context.Context,
		candidates []domain.Candidate,
		config Config,
		onProgress func(Progress),
	) ([]domain.ProbeResult, error)
}
```

```go
// Package scoring 从原始样本生成可解释的独立域名排名。
package scoring

// Ranker 定义应用层可调用的评分入口。
type Ranker interface {
	// Rank 按域名独立统计，并保留不可用和样本不足状态。
	Rank(results []domain.ProbeResult) map[string][]domain.RankedCandidate
}
```

```go
// Package hosts 管理 CloudRay 的 Hosts 区块和备份。
package hosts

// Manager 定义应用层可调用的 Hosts 操作。
type Manager interface {
	// Read 读取当前 Hosts 内容。
	Read(ctx context.Context) ([]byte, error)
	// Backup 保存当前 Hosts 快照并返回备份信息。
	Backup(ctx context.Context) (BackupInfo, error)
	// Preview 生成差异和原文件校验值，供用户确认并防止覆盖外部变更。
	Preview(ctx context.Context, mappings []domain.HostMapping) (ChangePreview, error)
	// Apply 校验用户确认的预览，备份成功后才写入管理区块。
	Apply(ctx context.Context, preview ChangePreview) (BackupInfo, error)
	// PreviewRestore 预览从备份恢复管理区块的变更。
	PreviewRestore(ctx context.Context, backupID string) (ChangePreview, error)
	// Restore 校验用户确认的预览，仅撤销管理区块的变更。
	Restore(ctx context.Context, preview ChangePreview) error
}

// ChangePreview 保存此次待确认的变更及其原文件校验值。
type ChangePreview struct {
	Diff         string   // 展示给用户的变更差异。
	OriginalHash [32]byte // 生成预览时原文件的 SHA-256 校验值。
}

// BackupInfo 标识一个已校验的 Hosts 快照。
type BackupInfo struct {
	ID        string    // 备份标识，用于查找和恢复。
	Path      string    // 本地备份路径。
	CreatedAt time.Time // 备份创建时间。
}
```

具体实现可调整接口形状，但应保持领域模型与 UI 解耦，并为平台相关操作提供可替换实现。

## 测速与排名规范

### 候选与探测

- 从 Cloudflare 官方 IPv4 CIDR 生成有界候选集，合并自定义 IP 并去重，不无上限展开地址池。
- 使用 TCP 443 初筛，并为 TCP 和 HTTPS 分别设置超时。
- 使用自定义 `http.Transport.DialContext` 将 TCP 连接定向到候选 IP；请求 URL 仍使用目标域名，以保持正确 SNI、证书验证与 HTTP `Host`。
- 为连接和整个请求设置超时；使用 `context.Context` 支持取消；并发数必须有上限。
- 关闭响应体，限制或禁用重定向，避免跳转到其他域名造成测量失真。
- 区分 TCP、TLS、TTFB 和总耗时，保留状态码、失败类型及服务端提供的 CF-Ray/Colo；未采集指标不按零值统计。
- 测试路径可配置，默认 `/`；结果应记录实际测试域名和时间。

### 排名规则

1. 每个域名独立计算，按候选展示成功率、P50/P95、抖动和有效样本数。失败和超时计入成功率分母。
2. 默认每个域名与候选 IP 配对做 10 次 HTTPS 测试，可选 5、10、20 或 30 次。正式排名至少需要 10 条测试记录。
3. 5 次采样为快速预览，标记“样本不足”，不进入正式 Top 10、不自动选优，也不能用于应用 Hosts。正式测速中的全失败或样本不足候选也不参与自动选优。
4. `scoring` 先执行淘汰规则，再结合成功率、延迟分位数和稳定性评分。规则、权重、阈值和同分顺序集中定义并由单元测试覆盖。

当前评分版本使用 0–100 分：成功率占 60 分，P95 延迟占 25 分（10 秒归一化上限），相邻有效成功延迟的平均绝对差占 15 分（5 秒归一化上限）。正式样本不足 10 条标记为“样本不足”；达到门槛但零成功的候选标记为“不可用”；只有至少一次成功且样本达标的候选进入 Top 10。相同分数按 IPv4 数值升序排列。取消的请求不计入已完成记录，失败和超时计入成功率分母；延迟分位数只使用成功请求中实际采集到的总耗时。

## GUI 页面与交互

### 主窗口

- 顶部：测试域名、测试状态、开始/停止按钮、最近测试时间。
- 中部：进度条及当前域名的 Top 10，展示排名、IP、成功率、延迟分位数、TTFB 和状态。
- 底部：当前选择 IP、Hosts 状态、“应用到 Hosts”和“恢复备份”操作。
- 设置对话框：域名、候选 IP、尝试次数、超时、并发数和测试路径。

### 选择规则

- 各域名首次完成正式测速后，默认选择各自排名第一的可用 IP。没有合格候选时不自动选择。
- 用户可以从排名第二及之后的可用候选中手动选择，并明确区分“当前选择”和“排名第一”。
- 手动选择后，重新测速时保留该选择；若该 IP 已不可用，应提示用户，不得悄悄切换。
- 提供显式“采用最佳 IP”操作。
- 应用或恢复 Hosts 前展示差异并要求确认。每个域名最多写入一个已确认的 IP。
- 所有耗时操作均应提供进度反馈；测速可以取消。

## Hosts 备份、应用和恢复

- macOS Hosts 路径为 `/etc/hosts`；Windows Hosts 位于系统目录下的 `drivers/etc/hosts`，实现时通过平台 API 获取系统目录，不硬编码盘符。
- 应用或恢复需要写权限时才启动独立授权助手：macOS 使用系统管理员授权对话框，Windows 使用 UAC，Linux 使用 `pkexec`/polkit；不会以管理员身份启动整个 GUI。Linux 未安装或未配置 `pkexec` 时，Hosts 写入会失败并提示原因。
- 每次应用前创建时间戳备份并验证可读，再执行写入；保留历史备份，不能覆盖唯一的原始备份。
- 只替换 `# BEGIN CloudRay` 与 `# END CloudRay` 之间的内容；首次应用时在文件末尾创建该区块。
- 保留区块外内容及原有换行风格。临时文件应与目标文件处于同一文件系统，写入成功后再替换原文件。
- 应用与恢复前检查预览后的外部修改，并检测管理区块外的同域名映射冲突；发现冲突时停止写入并提示用户。
- 恢复前校验备份，仅将 CloudRay 管理区块还原为备份中的状态；备份没有该区块时仅移除当前管理区块。保留备份后用户对区块外内容的修改。
- 将读取、备份和纯文本变更逻辑与平台提权分开。写权限不足时使用平台专用授权流程，并明确告知用户用途。

## 配置建议

首次启动时在用户配置目录创建配置文件：

```json
{
  "version": 1,
  "domains": [{"name": "worker.example.com", "selected_ip": ""}],
  "candidates": [],
  "attempts": 10,
  "tcp_timeout_ms": 1000,
  "https_timeout_ms": 2500,
  "concurrency": 32,
  "test_path": "/"
}
```

- 首版支持 Cloudflare 官方 IPv4 地址池与自定义候选 IP。JSON 配置带格式版本；应用状态从实际 Hosts 内容读取。
- 校验域名、IP、路径和参数范围；配置采用临时文件加原子替换写入。
- 配置和 Hosts 备份分开保存；不得把 DNS 查询结果误认为候选 IP 的测速结果。
- 手动选择按域名持久化；新一轮测速不自动覆盖已有手动选择。

## 开发阶段与任务

以下七步共同构成 [AGENTS.md](AGENTS.md) 定义的第一阶段交付。

### 阶段一：工程骨架

- 初始化 Go module、Fyne 主窗口、日志和配置目录。
- 建立上述目录和依赖边界。
- 增加基础启动与配置读取测试。

### 阶段二：领域与配置

- 定义领域模型、默认值和输入校验。
- 实现配置读写、原子保存和版本迁移。
- 测试无效 IP/域名、范围错误和损坏配置。

### 阶段三：候选池与测速

- 实现官方 IPv4 CIDR 获取、候选生成、去重和 TCP 443 初筛。
- 实现候选 IP 定向拨号及正确的 TLS SNI/Host 行为。
- 加入超时、并发上限、进度、取消和失败隔离。
- 使用本地测试服务器验证证书校验、定向连接和取消。

### 阶段四：结果统计与排名

- 按域名和候选 IP 汇总成功率、延迟分位数、抖动、TTFB 和失败原因。
- 实现 Top 10、不可用判定与 5 次快速预览。
- 覆盖高丢包、全失败、样本不足、同分等场景。

### 阶段五：结果 UI

- 展示测速进度和排名结果。
- 实现默认最佳 IP、手动选择、选择持久化及“采用最佳 IP”。
- 验证刷新结果不会静默覆盖用户选择。

### 阶段六：Hosts 管理

- 实现 Hosts 区块解析、差异预览、变更冲突检测、备份、应用和区块级恢复。
- 为文件变更逻辑编写临时目录测试，不在测试中写入真实系统 Hosts。
- 实现 macOS 和 Windows 权限不足时的用户提示及授权适配。

### 阶段七：跨平台打包与验收

- 为四个目标平台配置构建和打包流程。
- 在目标平台或匹配的 CI Runner 上验证启动、测速、选择和 Hosts 授权流程。
- 记录每个平台的构建、启动和核心功能测试结果。

## 验收标准

- HTTPS 连接定向到指定候选 IP，同时仍正确校验用户配置域名的 TLS 证书。
- 全失败 IP 不会被选为最佳；界面显示失败原因与样本信息。
- 每个域名独立排名并默认选择正式排名第一的可用 IP；手动切换后刷新不静默改选。5 次快速预览不会触发自动选择。
- Hosts 应用前确认差异并成功备份；恢复仅还原 CloudRay 管理区块，保留区块外的新修改；出现冲突时停止写入。
- 权限不足或写入失败时不破坏原文件，并给出明确错误信息。
- macOS Intel、macOS Apple Silicon、Windows x64 和 Windows ARM64 均有可启动产物及平台验证记录。
- 自动化测试覆盖探测、排名、配置和 Hosts 纯文本变更；发布产物包含版本和目标架构信息。
- 自编代码、测试和脚本具有与实现一致的中文注释。

## 提交给 AI Coding Agent 的执行指令

> 按“开发阶段与任务”顺序逐项实现。开始前检查仓库现状和适用的 `AGENTS.md`，给出简短计划后再修改。每阶段完成后运行对应测试并汇报结果。业务逻辑保持可单测，不将 Fyne 控件耦合进测速或 Hosts 模块。Hosts 写入必须先备份、只修改 CloudRay 标记区块，失败时保留原文件。跨平台功能不能只以交叉编译成功作为验收；需要在目标系统或对应 CI Runner 验证启动及权限流程。不要擅自加入与本项目无关的功能。
