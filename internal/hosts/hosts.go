// 文件职责：解析 CloudRay Hosts 管理区块，并安全预览、备份、应用和恢复文件变更。
package hosts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cloudray/internal/domain"
)

const (
	// beginMarker 标识 CloudRay 管理区块的起始行。
	beginMarker = "# BEGIN CloudRay"
	// endMarker 标识 CloudRay 管理区块的结束行。
	endMarker = "# END CloudRay"
)

// ChangePreview 保存需要用户确认的内容、原文件哈希和目标文本。
type ChangePreview struct {
	Diff         string   // 用于展示给用户的逐行差异。
	OriginalHash [32]byte // 预览生成时原文件的 SHA-256。
	content      []byte   // 用户确认后待写入的完整文件内容。
}

// BackupInfo 标识一个持久化的 Hosts 文件快照。
type BackupInfo struct {
	ID        string    // 备份文件名，可用于后续恢复。
	Path      string    // 备份文件的完整路径。
	CreatedAt time.Time // 备份创建时间。
}

// Manager 管理指定 Hosts 文件及其单独存放的备份。
type Manager struct {
	hostsPath string // Hosts 文件路径，由调用方或平台适配层提供。
	backupDir string // 备份目录，与配置文件分离。
}

// NewManager 创建文件 Hosts 管理器；调用方负责传入正确的平台路径及备份目录。
func NewManager(hostsPath, backupDir string) (*Manager, error) {
	if strings.TrimSpace(hostsPath) == "" || strings.TrimSpace(backupDir) == "" {
		return nil, errors.New("Hosts 文件路径和备份目录不能为空")
	}
	return &Manager{hostsPath: hostsPath, backupDir: backupDir}, nil
}

// Read 读取当前 Hosts 文件，不会尝试提权或修改文件。
func (manager *Manager) Read(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(manager.hostsPath)
	if err != nil {
		return nil, fmt.Errorf("读取 Hosts 文件: %w", err)
	}
	return content, nil
}

// Preview 为映射生成差异；区块外存在同域名映射时拒绝生成预览。
func (manager *Manager) Preview(ctx context.Context, mappings []domain.HostMapping) (ChangePreview, error) {
	current, err := manager.Read(ctx)
	if err != nil {
		return ChangePreview{}, err
	}
	updated, err := replaceManagedBlock(current, mappings)
	if err != nil {
		return ChangePreview{}, err
	}
	return ChangePreview{Diff: textDiff(current, updated), OriginalHash: sha256.Sum256(current), content: updated}, nil
}

// Apply 验证预览仍对应当前文件，备份并验证成功后才原子替换目标文件。
func (manager *Manager) Apply(ctx context.Context, preview ChangePreview) (BackupInfo, error) {
	if err := ctx.Err(); err != nil {
		return BackupInfo{}, err
	}
	current, err := os.ReadFile(manager.hostsPath)
	if err != nil {
		return BackupInfo{}, fmt.Errorf("读取 Hosts 文件: %w", err)
	}
	if sha256.Sum256(current) != preview.OriginalHash {
		return BackupInfo{}, errors.New("Hosts 文件在预览后已发生变化，请重新预览")
	}
	if preview.content == nil {
		return BackupInfo{}, errors.New("Hosts 预览无效，请重新生成预览")
	}
	if err := ctx.Err(); err != nil {
		return BackupInfo{}, err
	}
	backup, err := manager.createBackup(current)
	if err != nil {
		return BackupInfo{}, err
	}
	if err := atomicReplace(manager.hostsPath, preview.content); err != nil {
		return BackupInfo{}, fmt.Errorf("写入 Hosts 文件失败（备份保留于 %s）: %w", backup.Path, err)
	}
	return backup, nil
}

// Backup 保存并校验当前 Hosts 文件快照。
func (manager *Manager) Backup(ctx context.Context) (BackupInfo, error) {
	content, err := manager.Read(ctx)
	if err != nil {
		return BackupInfo{}, err
	}
	return manager.createBackup(content)
}

// ListBackups 返回 CloudRay Hosts 备份，按创建时间从新到旧排列。
func (manager *Manager) ListBackups(ctx context.Context) ([]BackupInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(manager.backupDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 Hosts 备份目录: %w", err)
	}
	backups := make([]BackupInfo, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "hosts-") || !strings.HasSuffix(entry.Name(), ".bak") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("读取 Hosts 备份信息: %w", err)
		}
		createdAt := info.ModTime().UTC()
		stamp := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), "hosts-"), filepath.Ext(entry.Name()))
		if timestamp, _, ok := strings.Cut(stamp, "-"); ok {
			if parsed, err := time.Parse("20060102T150405.000000000", timestamp); err == nil {
				createdAt = parsed.UTC()
			}
		}
		backups = append(backups, BackupInfo{ID: entry.Name(), Path: filepath.Join(manager.backupDir, entry.Name()), CreatedAt: createdAt})
	}
	sort.Slice(backups, func(left, right int) bool {
		if backups[left].CreatedAt.Equal(backups[right].CreatedAt) {
			return backups[left].ID > backups[right].ID
		}
		return backups[left].CreatedAt.After(backups[right].CreatedAt)
	})
	return backups, nil
}

// PreviewRestore 只把备份中的 CloudRay 管理区块恢复到当前文件。
func (manager *Manager) PreviewRestore(ctx context.Context, backupID string) (ChangePreview, error) {
	if err := ctx.Err(); err != nil {
		return ChangePreview{}, err
	}
	if filepath.Base(backupID) != backupID || backupID == "." || backupID == ".." {
		return ChangePreview{}, errors.New("备份标识无效")
	}
	backup, err := os.ReadFile(filepath.Join(manager.backupDir, backupID))
	if err != nil {
		return ChangePreview{}, fmt.Errorf("读取 Hosts 备份: %w", err)
	}
	current, err := manager.Read(ctx)
	if err != nil {
		return ChangePreview{}, err
	}
	updated, err := restoreManagedBlock(current, backup)
	if err != nil {
		return ChangePreview{}, err
	}
	return ChangePreview{Diff: textDiff(current, updated), OriginalHash: sha256.Sum256(current), content: updated}, nil
}

// Restore 检查预览后的文件变化，并仅写入已生成预览中的区块恢复结果。
func (manager *Manager) Restore(ctx context.Context, preview ChangePreview) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := os.ReadFile(manager.hostsPath)
	if err != nil {
		return fmt.Errorf("读取 Hosts 文件: %w", err)
	}
	if sha256.Sum256(current) != preview.OriginalHash {
		return errors.New("Hosts 文件在恢复预览后已发生变化，请重新预览")
	}
	if preview.content == nil {
		return errors.New("Hosts 恢复预览无效，请重新生成预览")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	backup, err := manager.createBackup(current)
	if err != nil {
		return fmt.Errorf("恢复前备份当前 Hosts: %w", err)
	}
	if err := atomicReplace(manager.hostsPath, preview.content); err != nil {
		return fmt.Errorf("恢复 Hosts 管理区块失败（当前文件备份保留于 %s）: %w", backup.Path, err)
	}
	return nil
}

// createBackup 使用唯一名称保存快照，并回读验证完整性；应用配置目录限制为仅当前用户可访问。
func (manager *Manager) createBackup(content []byte) (BackupInfo, error) {
	if err := os.MkdirAll(manager.backupDir, 0o700); err != nil {
		return BackupInfo{}, fmt.Errorf("创建 Hosts 备份目录: %w", err)
	}
	createdAt := time.Now().UTC()
	file, err := os.CreateTemp(manager.backupDir, "hosts-"+createdAt.Format("20060102T150405.000000000")+"-*.bak")
	if err != nil {
		return BackupInfo{}, fmt.Errorf("创建 Hosts 备份: %w", err)
	}
	path := file.Name()
	if err := file.Chmod(0o644); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return BackupInfo{}, fmt.Errorf("设置 Hosts 备份权限: %w", err)
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return BackupInfo{}, fmt.Errorf("写入 Hosts 备份: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return BackupInfo{}, fmt.Errorf("同步 Hosts 备份: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return BackupInfo{}, fmt.Errorf("关闭 Hosts 备份: %w", err)
	}
	verified, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(verified, content) {
		_ = os.Remove(path)
		if err != nil {
			return BackupInfo{}, fmt.Errorf("验证 Hosts 备份: %w", err)
		}
		return BackupInfo{}, errors.New("验证 Hosts 备份失败：内容不一致")
	}
	return BackupInfo{ID: filepath.Base(path), Path: path, CreatedAt: createdAt}, nil
}

// replaceManagedBlock 校验映射、冲突和区块格式后生成完整的新文件内容。
func replaceManagedBlock(original []byte, mappings []domain.HostMapping) ([]byte, error) {
	lines, newline, trailingNewline := splitLines(original)
	start, end, err := managedRange(lines)
	if err != nil {
		return nil, err
	}
	if err := validateMappings(mappings); err != nil {
		return nil, err
	}
	managed := make(map[string]struct{}, len(mappings))
	for _, mapping := range mappings {
		managed[strings.ToLower(strings.TrimSuffix(mapping.Domain, "."))] = struct{}{}
	}
	for index, line := range lines {
		if start >= 0 && index >= start && index <= end {
			continue
		}
		for _, domainName := range hostNames(line) {
			if _, exists := managed[domainName]; exists {
				return nil, fmt.Errorf("域名 %q 已在 CloudRay 管理区块外配置；请先手动解决冲突", domainName)
			}
		}
	}
	block := []string{beginMarker}
	for _, mapping := range mappings {
		block = append(block, mapping.IP.String()+"\t"+strings.ToLower(strings.TrimSuffix(mapping.Domain, ".")))
	}
	block = append(block, endMarker)
	if start >= 0 {
		lines = append(append(append([]string{}, lines[:start]...), block...), lines[end+1:]...)
	} else {
		lines = append(lines, block...)
	}
	return joinLines(lines, newline, trailingNewline), nil
}

// restoreManagedBlock 将备份中的管理区块恢复，原文件其余行保持不变。
func restoreManagedBlock(current, backup []byte) ([]byte, error) {
	currentLines, newline, trailingNewline := splitLines(current)
	backupLines, _, backupTrailingNewline := splitLines(backup)
	currentStart, currentEnd, err := managedRange(currentLines)
	if err != nil {
		return nil, err
	}
	backupStart, backupEnd, err := managedRange(backupLines)
	if err != nil {
		return nil, fmt.Errorf("备份中的 CloudRay 管理区块无效: %w", err)
	}
	if backupStart >= 0 {
		wanted := make(map[string]struct{})
		for _, line := range backupLines[backupStart+1 : backupEnd] {
			for _, name := range hostNames(line) {
				wanted[name] = struct{}{}
			}
		}
		for index, line := range currentLines {
			if currentStart >= 0 && index >= currentStart && index <= currentEnd {
				continue
			}
			for _, name := range hostNames(line) {
				if _, exists := wanted[name]; exists {
					return nil, fmt.Errorf("域名 %q 已在 CloudRay 管理区块外配置；请先手动解决冲突", name)
				}
			}
		}
	}
	managedBlockAtEOF := currentStart >= 0 && currentEnd == len(currentLines)-1
	if currentStart >= 0 {
		currentLines = append(append([]string{}, currentLines[:currentStart]...), currentLines[currentEnd+1:]...)
	}
	if backupStart >= 0 {
		block := backupLines[backupStart : backupEnd+1]
		insertAt := len(currentLines)
		if currentStart >= 0 {
			insertAt = currentStart
			if insertAt > len(currentLines) {
				insertAt = len(currentLines)
			}
		}
		currentLines = append(currentLines, make([]string, len(block))...)
		copy(currentLines[insertAt+len(block):], currentLines[insertAt:len(currentLines)-len(block)])
		copy(currentLines[insertAt:], block)
	} else if currentStart >= 0 && currentStart == len(currentLines) {
		currentLines = currentLines[:currentStart]
	}
	if backupStart < 0 && managedBlockAtEOF {
		trailingNewline = backupTrailingNewline
	}
	return joinLines(currentLines, newline, trailingNewline), nil
}

// validateMappings 拒绝空域名、无效 IPv4 和重复域名/IP，避免生成歧义映射。
func validateMappings(mappings []domain.HostMapping) error {
	seen := make(map[string]struct{}, len(mappings))
	for _, mapping := range mappings {
		domainName := strings.TrimSuffix(strings.TrimSpace(mapping.Domain), ".")
		if domainName == "" || strings.ContainsAny(domainName, " \t\r\n#") {
			return fmt.Errorf("Hosts 映射域名无效: %q", mapping.Domain)
		}
		if !mapping.IP.IsValid() || !mapping.IP.Is4() {
			return fmt.Errorf("域名 %q 的映射地址必须是有效 IPv4", domainName)
		}
		key := strings.ToLower(domainName)
		if _, exists := seen[key]; exists {
			return fmt.Errorf("域名 %q 存在重复映射", domainName)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// managedRange 查找唯一且顺序正确的 CloudRay 标记区块；缺少区块返回 -1。
func managedRange(lines []string) (int, int, error) {
	start, end := -1, -1
	for index, line := range lines {
		switch strings.TrimSuffix(line, "\r") {
		case beginMarker:
			if start >= 0 || end >= 0 {
				return -1, -1, errors.New("Hosts 中 CloudRay 起始标记重复或顺序错误")
			}
			start = index
		case endMarker:
			if start < 0 || end >= 0 {
				return -1, -1, errors.New("Hosts 中 CloudRay 结束标记重复或顺序错误")
			}
			end = index
		}
	}
	if start >= 0 && end < 0 {
		return -1, -1, errors.New("Hosts 缺少 CloudRay 结束标记")
	}
	if start < 0 && end >= 0 {
		return -1, -1, errors.New("Hosts 缺少 CloudRay 起始标记")
	}
	return start, end, nil
}

// hostNames 解析 Hosts 行中的域名，忽略注释、空行和无效地址行。
func hostNames(line string) []string {
	line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return nil
	}
	if _, err := netip.ParseAddr(fields[0]); err != nil {
		return nil
	}
	names := make([]string, 0, len(fields)-1)
	for _, name := range fields[1:] {
		names = append(names, strings.ToLower(strings.TrimSuffix(name, ".")))
	}
	return names
}

// splitLines 拆分 Hosts 文本并保留其 CRLF/LF 风格和末尾换行状态。
func splitLines(content []byte) ([]string, string, bool) {
	text := string(content)
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	trailingNewline := strings.HasSuffix(text, "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil, newline, trailingNewline
	}
	return strings.Split(text, "\n"), newline, trailingNewline
}

// joinLines 按原换行风格重建文件，并保留是否存在末尾换行。
func joinLines(lines []string, newline string, trailingNewline bool) []byte {
	text := strings.Join(lines, newline)
	if trailingNewline && len(lines) > 0 {
		text += newline
	}
	return []byte(text)
}

// textDiff 生成轻量可读差异；完整差异仅用于确认界面，不参与写入校验。
func textDiff(before, after []byte) string {
	if bytes.Equal(before, after) {
		return "Hosts 内容无需变更"
	}
	beforeLines, _, _ := splitLines(before)
	afterLines, _, _ := splitLines(after)
	var diff strings.Builder
	diff.WriteString("--- 当前 Hosts\n+++ 预览 Hosts\n")
	for _, line := range beforeLines {
		diff.WriteString("- " + line + "\n")
	}
	for _, line := range afterLines {
		diff.WriteString("+ " + line + "\n")
	}
	return diff.String()
}

// atomicReplace 在目标文件同目录写入并同步临时文件，再替换目标文件。
func atomicReplace(path string, content []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("检查 Hosts 文件: %w", err)
	}
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".cloudray-hosts-*.tmp")
	if err != nil {
		return fmt.Errorf("创建 Hosts 临时文件: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(info.Mode().Perm()); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("设置 Hosts 临时文件权限: %w", err)
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("写入 Hosts 临时文件: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("同步 Hosts 临时文件: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("关闭 Hosts 临时文件: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("替换 Hosts 文件: %w", err)
	}
	return nil
}
