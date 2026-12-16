// 文件职责：提供域名与候选配置、后台测速进度及按域名展示的排名界面。
package ui

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"cloudray/internal/app"
	"cloudray/internal/config"
	"cloudray/internal/domain"
	"cloudray/internal/hosts"
	"cloudray/internal/platform"
	"cloudray/internal/probe"
	"cloudray/internal/scoring"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// screenState 保存主界面状态和运行中的测速取消函数。
type screenState struct {
	service       *app.Service                        // 负责配置和测速用例的应用服务。
	hosts         *hosts.Manager                      // 负责 Hosts 差异预览和确认后的备份写入。
	configDir     string                              // 授权助手请求与备份所在的用户配置目录。
	domainSelect  *widget.Select                      // 当前查看排名的域名。
	status        *widget.Label                       // 操作和测速状态文字。
	progress      *widget.ProgressBar                 // 当前阶段的完成比例。
	results       map[string][]domain.RankedCandidate // 各域名最近的排名和诊断结果。
	runCancel     context.CancelFunc                  // 正在运行的测速取消函数。
	table         *widget.Table                       // 候选结果表。
	selectedLabel *widget.Label                       // 当前保存选择的候选地址。
	bestButton    *widget.Button                      // 显式采用当前域名最佳候选。
}

// NewHome 创建主界面及关闭时取消后台任务的回调。
func NewHome(service *app.Service, hostsManager *hosts.Manager, configDir string, window fyne.Window) (*fyne.Container, func()) {
	state := &screenState{service: service, hosts: hostsManager, configDir: configDir, results: make(map[string][]domain.RankedCandidate)}
	settings := service.Config()
	domainInput := widget.NewMultiLineEntry()
	domainInput.SetPlaceHolder("每行一个 Workers 自定义域名，例如 workers.example.com")
	domainNames := make([]string, 0, len(settings.Domains))
	for _, item := range settings.Domains {
		domainNames = append(domainNames, item.Name)
	}
	domainInput.SetText(strings.Join(domainNames, "\n"))
	candidateInput := widget.NewMultiLineEntry()
	candidateInput.SetPlaceHolder("可选：每行一个自定义 IPv4 候选")
	candidateInput.SetText(strings.Join(settings.Candidates, "\n"))
	attempts := widget.NewSelect([]string{"5 次快速预览", "10 次正式测速", "20 次正式测速", "30 次正式测速"}, nil)
	attempts.SetSelected(fmt.Sprintf("%d 次%s", settings.Attempts, attemptLabel(settings.Attempts)))
	state.status = widget.NewLabel("就绪。测速将获取 Cloudflare 官方 IPv4 网段，并合并自定义候选。")
	state.progress = widget.NewProgressBar()
	state.progress.Hide()
	state.selectedLabel = widget.NewLabel("当前选择：未选择")
	state.domainSelect = widget.NewSelect(domainNames, func(string) { state.refreshTable() })
	state.table = widget.NewTable(
		func() (int, int) { return state.tableDimensions() },
		func() fyne.CanvasObject { return widget.NewLabel("候选") },
		func(id widget.TableCellID, object fyne.CanvasObject) { state.updateCell(id, object) },
	)
	state.table.OnSelected = func(id widget.TableCellID) { state.selectRow(id.Row) }
	state.table.SetColumnWidth(0, 150)
	state.table.SetColumnWidth(1, 120)
	state.table.SetColumnWidth(2, 160)
	state.table.SetColumnWidth(3, 130)
	state.table.SetColumnWidth(4, 110)
	state.table.SetColumnWidth(5, 240)
	state.bestButton = widget.NewButton("采用最佳 IP", state.selectBest)
	state.bestButton.Disable()
	hostsButton := widget.NewButton("预览并应用 Hosts", func() { state.previewAndApplyHosts(window) })
	restoreHostsButton := widget.NewButton("恢复 Hosts 备份", func() { state.chooseHostsBackup(window) })

	saveButton := widget.NewButton("保存配置", func() {
		updated := settingsFromInputs(state.service.Config(), domainInput.Text, candidateInput.Text, attempts.Selected)
		if err := state.service.SaveConfig(updated); err != nil {
			state.status.SetText("配置保存失败：" + err.Error())
			return
		}
		state.domainSelect.Options = domainNamesFromConfig(updated)
		state.domainSelect.Refresh()
		if len(state.domainSelect.Options) > 0 && !contains(state.domainSelect.Options, state.domainSelect.Selected) {
			state.domainSelect.SetSelected(state.domainSelect.Options[0])
		}
		state.status.SetText("配置已保存。刷新测速不会覆盖已有的手动选择。")
	})
	var runButton *widget.Button
	stopButton := widget.NewButton("停止测速", func() {
		if state.runCancel != nil {
			state.runCancel()
		}
	})
	stopButton.Disable()
	runButton = widget.NewButton("开始测速", func() {
		updated := settingsFromInputs(state.service.Config(), domainInput.Text, candidateInput.Text, attempts.Selected)
		if err := state.service.SaveConfig(updated); err != nil {
			state.status.SetText("配置无效：" + err.Error())
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		state.runCancel = cancel
		state.results = make(map[string][]domain.RankedCandidate)
		state.refreshTable()
		runButton.Disable()
		stopButton.Enable()
		state.progress.SetValue(0)
		state.progress.Show()
		state.status.SetText("正在获取候选地址…")
		go func() {
			rankings, err := state.service.RunTestsWithUpdates(ctx, func(update probe.Progress, current []app.DomainRanking) {
				fyne.Do(func() {
					applyRankings(state, current)
					state.status.SetText(progressText(update))
					if update.Total > 0 {
						state.progress.SetValue(float64(update.Completed) / float64(update.Total))
					}
				})
			})
			cancel()
			fyne.Do(func() {
				state.runCancel = nil
				runButton.Enable()
				stopButton.Disable()
				if err != nil {
					if errors.Is(err, context.Canceled) {
						state.status.SetText("测速已取消。已完成样本保留，取消中的请求不计入进度。")
					} else {
						state.status.SetText("测速未完成：" + err.Error())
					}
					return
				}
				applyRankings(state, rankings)
				state.progress.SetValue(1)
				state.status.SetText("测速完成。排名已按完成样本实时更新；样本不足或不可用的候选不会进入正式 Top 10。")
			})
		}()
	})
	if len(domainNames) > 0 {
		state.domainSelect.SetSelected(domainNames[0])
	}

	controls := container.NewVBox(
		widget.NewLabelWithStyle("CloudRay · Cloudflare IP 优选", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewForm(
			widget.NewFormItem("Workers 域名", domainInput),
			widget.NewFormItem("自定义 IPv4", candidateInput),
			widget.NewFormItem("采样次数", attempts),
		),
		container.NewHBox(saveButton, runButton, stopButton),
		state.progress,
		state.status,
		widget.NewSeparator(),
		container.NewHBox(widget.NewLabel("查看域名："), state.domainSelect, state.selectedLabel, state.bestButton, hostsButton, restoreHostsButton),
	)
	results := container.NewBorder(
		container.NewVBox(widget.NewLabel("排名（仅正式合格候选可选；预览/失败样本仅作诊断）")),
		nil, nil, nil,
		state.table,
	)
	state.refreshTable()
	return container.NewBorder(controls, nil, nil, nil, results), func() {
		if state.runCancel != nil {
			state.runCancel()
		}
	}
}

// applyRankings 将排名快照写入界面状态并刷新表格，不改变持久化选择。
func applyRankings(state *screenState, rankings []app.DomainRanking) {
	for _, ranking := range rankings {
		state.results[ranking.Domain] = ranking.Candidates
	}
	state.domainSelect.Options = domainNamesFromRankings(rankings)
	state.domainSelect.Refresh()
	if len(state.domainSelect.Options) > 0 && !contains(state.domainSelect.Options, state.domainSelect.Selected) {
		state.domainSelect.SetSelected(state.domainSelect.Options[0])
	}
	state.refreshTable()
}

// tableDimensions 返回表格当前行列数。
func (state *screenState) tableDimensions() (int, int) {
	// 表头作为表格首行渲染，确保标题与数据使用相同列宽。
	rows := state.visibleCandidates()
	return len(rows) + 1, 6
}

// visibleCandidates 显示正式排名 Top 10；没有正式排名时显示最多十条诊断结果。
func (state *screenState) visibleCandidates() []domain.RankedCandidate {
	all := state.results[state.domainSelect.Selected]
	if top := scoring.TopCandidates(all); len(top) > 0 {
		return top
	}
	if len(all) > scoring.TopLimit {
		return all[:scoring.TopLimit]
	}
	return all
}

// updateCell 将排名指标格式化为对应表格单元格内容。
func (state *screenState) updateCell(id widget.TableCellID, object fyne.CanvasObject) {
	label := object.(*widget.Label)
	if id.Row == 0 {
		headers := []string{"候选 IP", "成功率", "P50 / P95", "TTFB P50", "抖动", "状态 / 失败原因"}
		label.TextStyle = fyne.TextStyle{Bold: true}
		label.SetText(headers[id.Col])
		return
	}
	label.TextStyle = fyne.TextStyle{}
	rows := state.visibleCandidates()
	index := id.Row - 1
	if index < 0 || index >= len(rows) {
		label.SetText("")
		return
	}
	candidate := rows[index]
	values := []string{
		candidate.Candidate.IP.String(),
		fmt.Sprintf("%.1f%%（%d/%d）", candidate.SuccessRate*100, candidate.Successes, candidate.TotalAttempts),
		formatDuration(candidate.P50) + " / " + formatDuration(candidate.P95),
		formatDuration(candidate.TTFBP50),
		formatDuration(candidate.Jitter),
		statusText(candidate),
	}
	label.SetText(values[id.Col])
}

// selectRow 仅允许用户选择正式 Top 10 中的可用候选。
func (state *screenState) selectRow(row int) {
	if row <= 0 {
		return
	}
	row--
	visible := state.visibleCandidates()
	if row < 0 || row >= len(visible) {
		return
	}
	selected := visible[row]
	if selected.Status != scoring.StatusRanked || !isTopCandidate(selected.Candidate.IP, scoring.TopCandidates(state.results[state.domainSelect.Selected])) {
		state.status.SetText("该候选样本不足或不可用，不能应用到 Hosts。")
		return
	}
	state.persistSelection(selected.Candidate.IP)
}

// selectBest 显式采用当前域名评分最高的正式候选。
func (state *screenState) selectBest() {
	top := scoring.TopCandidates(state.results[state.domainSelect.Selected])
	if len(top) == 0 {
		state.status.SetText("当前域名没有可选的正式排名候选。")
		return
	}
	state.persistSelection(top[0].Candidate.IP)
}

// persistSelection 保存选择并刷新界面状态。
func (state *screenState) persistSelection(ip netip.Addr) {
	if err := state.service.SelectIP(state.domainSelect.Selected, ip); err != nil {
		state.status.SetText("保存候选选择失败：" + err.Error())
		return
	}
	state.selectedLabel.SetText("当前选择：" + ip.String())
	state.status.SetText("已保存所选候选；该选择会保留在后续测速结果中。")
}

// previewAndApplyHosts 仅收集已保存选择，展示差异并在用户确认后备份写入。
func (state *screenState) previewAndApplyHosts(window fyne.Window) {
	settings := state.service.Config()
	mappings := make([]domain.HostMapping, 0, len(settings.Domains))
	for _, target := range settings.Domains {
		ip, err := netip.ParseAddr(target.SelectedIP)
		if err != nil || !ip.Is4() {
			state.status.SetText("Hosts 未修改：请先为每个域名选择有效的已测速 IPv4。")
			return
		}
		if !isTopCandidate(ip, scoring.TopCandidates(state.results[target.Name])) {
			state.status.SetText("Hosts 未修改：每个选择都必须是本次正式 Top 10 中的合格候选。")
			return
		}
		mappings = append(mappings, domain.HostMapping{Domain: target.Name, IP: ip})
	}
	preview, err := state.hosts.Preview(context.Background(), mappings)
	if err != nil {
		state.status.SetText("Hosts 预览失败：" + err.Error())
		return
	}
	if preview.Diff == "" {
		state.status.SetText("Hosts 已与当前选择一致，无需修改。")
		return
	}
	diff := widget.NewMultiLineEntry()
	diff.SetText(preview.Diff)
	diff.Disable()
	dialog.ShowCustomConfirm("确认 Hosts 变更", "确认应用", "取消", container.NewScroll(diff), func(confirmed bool) {
		if !confirmed {
			state.status.SetText("已取消 Hosts 修改，文件未变更。")
			return
		}
		backup, err := platform.ApplyHosts(context.Background(), state.hosts, state.configDir, mappings, preview)
		if err != nil {
			state.status.SetText("Hosts 应用失败；未静默提权：" + err.Error())
			return
		}
		state.status.SetText("Hosts 已应用，原文件备份：" + backup.Path)
	}, window)
}

// chooseHostsBackup 选择一个已有备份，预览区块级恢复差异并在确认后执行恢复。
func (state *screenState) chooseHostsBackup(window fyne.Window) {
	backups, err := state.hosts.ListBackups(context.Background())
	if err != nil {
		state.status.SetText("读取 Hosts 备份失败：" + err.Error())
		return
	}
	if len(backups) == 0 {
		state.status.SetText("没有可恢复的 Hosts 备份。")
		return
	}
	options := make([]string, 0, len(backups))
	for _, backup := range backups {
		options = append(options, backup.CreatedAt.Local().Format("2006-01-02 15:04:05")+" · "+backup.ID)
	}
	optionIDs := make(map[string]string, len(options))
	for index, option := range options {
		optionIDs[option] = backups[index].ID
	}
	backupSelect := widget.NewSelect(options, nil)
	backupSelect.SetSelected(options[0])
	var selectionDialog *dialog.CustomDialog
	selectionDialog = dialog.NewCustom("选择 Hosts 备份", "取消", container.NewVBox(
		widget.NewLabel("恢复只会还原 CloudRay 管理区块，区块外内容会保留。"),
		backupSelect,
		widget.NewButton("预览恢复差异", func() {
			selectionDialog.Hide()
			option := backupSelect.Selected
			backupID := optionIDs[option]
			if backupID == "" {
				return
			}
			preview, err := state.hosts.PreviewRestore(context.Background(), backupID)
			if err != nil {
				state.status.SetText("生成 Hosts 恢复预览失败：" + err.Error())
				return
			}
			if preview.Diff == "" {
				state.status.SetText("当前 Hosts 管理区块与所选备份一致，无需恢复。")
				return
			}
			diff := widget.NewMultiLineEntry()
			diff.SetText(preview.Diff)
			diff.Disable()
			dialog.ShowCustomConfirm("确认恢复 Hosts", "确认恢复", "取消", container.NewScroll(diff), func(confirmed bool) {
				if !confirmed {
					state.status.SetText("已取消 Hosts 恢复，文件未变更。")
					return
				}
				if err := platform.RestoreHosts(context.Background(), state.hosts, state.configDir, backupID, preview); err != nil {
					state.status.SetText("Hosts 恢复失败：" + err.Error())
					return
				}
				state.status.SetText("Hosts 管理区块已恢复；恢复前的当前文件已另行备份。")
			}, window)
		}),
	), window)
	selectionDialog.Show()
}

// refreshTable 更新当前域名的排名展示和已保存选择提示。
func (state *screenState) refreshTable() {
	if state.table == nil {
		return
	}
	state.table.Refresh()
	selectedIP := "未选择"
	for _, item := range state.service.Config().Domains {
		if item.Name == state.domainSelect.Selected && item.SelectedIP != "" {
			selectedIP = item.SelectedIP
			break
		}
	}
	state.selectedLabel.SetText("当前选择：" + selectedIP)
	state.bestButton.Disable()
	if len(scoring.TopCandidates(state.results[state.domainSelect.Selected])) > 0 {
		state.bestButton.Enable()
	}
}

// settingsFromInputs 复制当前设置并解析域名、候选和采样次数输入。
func settingsFromInputs(previous config.Config, domains, candidates, attemptSelection string) config.Config {
	updated := previous
	updated.Domains = make([]config.DomainConfig, 0)
	for _, name := range strings.Fields(domains) {
		var savedIP string
		for _, old := range previous.Domains {
			if strings.EqualFold(old.Name, name) {
				savedIP = old.SelectedIP
				break
			}
		}
		updated.Domains = append(updated.Domains, config.DomainConfig{Name: name, SelectedIP: savedIP})
	}
	updated.Candidates = strings.Fields(candidates)
	switch {
	case strings.HasPrefix(attemptSelection, "5 "):
		updated.Attempts = 5
	case strings.HasPrefix(attemptSelection, "10 "):
		updated.Attempts = 10
	case strings.HasPrefix(attemptSelection, "20 "):
		updated.Attempts = 20
	case strings.HasPrefix(attemptSelection, "30 "):
		updated.Attempts = 30
	}
	return updated
}

// domainNamesFromConfig 提取当前配置中的域名选项。
func domainNamesFromConfig(settings config.Config) []string {
	values := make([]string, 0, len(settings.Domains))
	for _, item := range settings.Domains {
		values = append(values, item.Name)
	}
	return values
}

// domainNamesFromRankings 提取测速结果中的域名选项。
func domainNamesFromRankings(rankings []app.DomainRanking) []string {
	values := make([]string, 0, len(rankings))
	for _, item := range rankings {
		values = append(values, item.Domain)
	}
	return values
}

// attemptLabel 返回采样次数对应的界面说明。
func attemptLabel(attempts int) string {
	if attempts == 5 {
		return "快速预览"
	}
	return "正式测速"
}

// progressText 将探测阶段和任务进度转换为用户可见文本。
func progressText(update probe.Progress) string {
	stage := "TCP 443 初筛"
	if update.Stage == probe.StageHTTPS {
		stage = "HTTPS 多轮测速"
	}
	return fmt.Sprintf("%s：%d / %d", stage, update.Completed, update.Total)
}

// formatDuration 格式化有效耗时并以破折号表示缺失数据。
func formatDuration(value *time.Duration) string {
	if value == nil {
		return "—"
	}
	return value.Round(time.Microsecond).String()
}

// statusText 将领域状态和首要失败原因转换为简明说明。
func statusText(candidate domain.RankedCandidate) string {
	switch candidate.Status {
	case scoring.StatusRanked:
		return fmt.Sprintf("可排名 · %.2f 分", candidate.Score)
	case scoring.StatusUnavailable:
		return "不可用 · 全部失败"
	default:
		if len(candidate.FailureReasons) > 0 {
			return "样本不足 · " + candidate.FailureReasons[0].Reason
		}
		return "样本不足"
	}
}

// isTopCandidate 判断指定 IP 是否位于当前正式 Top 10。
func isTopCandidate(ip netip.Addr, top []domain.RankedCandidate) bool {
	for _, candidate := range top {
		if candidate.Candidate.IP == ip {
			return true
		}
	}
	return false
}

// contains 检查下拉选项是否包含指定域名。
func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
