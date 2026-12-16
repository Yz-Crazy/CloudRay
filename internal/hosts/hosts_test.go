// 文件职责：使用临时 Hosts 文件验证 CloudRay 管理区块、备份、冲突和恢复行为。
package hosts

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudray/internal/domain"
)

// newTestManager 创建完全位于临时目录中的 Hosts 管理器。
func newTestManager(t *testing.T, initial string) (*Manager, string) {
	t.Helper()
	directory := t.TempDir()
	hostsPath := filepath.Join(directory, "hosts")
	if err := os.WriteFile(hostsPath, []byte(initial), 0o640); err != nil {
		t.Fatalf("写入测试 Hosts: %v", err)
	}
	manager, err := NewManager(hostsPath, filepath.Join(directory, "backups"))
	if err != nil {
		t.Fatalf("创建测试管理器: %v", err)
	}
	return manager, hostsPath
}

// TestPreviewPreservesCRLFAndRejectsConflicts 覆盖 CRLF 区块替换和区块外冲突检测。
func TestPreviewPreservesCRLFAndRejectsConflicts(t *testing.T) {
	manager, _ := newTestManager(t, "127.0.0.1 localhost\r\n# user data\r\n")
	mapping := domain.HostMapping{Domain: "worker.example.com", IP: netip.MustParseAddr("104.16.1.2")}
	preview, err := manager.Preview(context.Background(), []domain.HostMapping{mapping})
	if err != nil {
		t.Fatalf("生成预览: %v", err)
	}
	if !strings.Contains(preview.Diff, "+ # BEGIN CloudRay") {
		t.Fatalf("差异没有包含管理区块: %s", preview.Diff)
	}
	withoutCRLF := strings.ReplaceAll(string(preview.content), "\r\n", "")
	if strings.Contains(withoutCRLF, "\n") {
		t.Fatal("生成文件混用了 LF 和 CRLF")
	}
	if _, err := replaceManagedBlock([]byte("203.0.113.1 worker.example.com\n"), []domain.HostMapping{mapping}); err == nil {
		t.Fatal("区块外已有同域名映射时应拒绝")
	}
}

// TestManagedRangeRejectsMalformedMarkers 覆盖标记缺失、重复和顺序错误。
func TestManagedRangeRejectsMalformedMarkers(t *testing.T) {
	cases := []string{
		"# END CloudRay\n",
		"# BEGIN CloudRay\n",
		"# BEGIN CloudRay\n# END CloudRay\n# END CloudRay\n",
		"# BEGIN CloudRay\n# END CloudRay\n# BEGIN CloudRay\n",
	}
	for _, input := range cases {
		if _, _, err := managedRange(strings.Split(strings.TrimSuffix(input, "\n"), "\n")); err == nil {
			t.Errorf("管理标记异常时应报错: %q", input)
		}
	}
}

// TestApplyBacksUpAndDetectsExternalChanges 验证备份先于写入且预览失效时不覆盖文件。
func TestApplyBacksUpAndDetectsExternalChanges(t *testing.T) {
	manager, hostsPath := newTestManager(t, "127.0.0.1 localhost\n")
	preview, err := manager.Preview(context.Background(), []domain.HostMapping{{Domain: "worker.example.com", IP: netip.MustParseAddr("104.16.1.2")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n# outside edit\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Apply(context.Background(), preview); err == nil {
		t.Fatal("预览后外部变更应阻止应用")
	}
	current, _ := os.ReadFile(hostsPath)
	if !strings.Contains(string(current), "# outside edit") {
		t.Fatal("外部修改被覆盖")
	}
	preview, err = manager.Preview(context.Background(), []domain.HostMapping{{Domain: "worker.example.com", IP: netip.MustParseAddr("104.16.1.2")}})
	if err != nil {
		t.Fatal(err)
	}
	backup, err := manager.Apply(context.Background(), preview)
	if err != nil {
		t.Fatalf("应用预览: %v", err)
	}
	backupContent, err := os.ReadFile(backup.Path)
	if err != nil || string(backupContent) != "127.0.0.1 localhost\n# outside edit\n" {
		t.Fatalf("备份不是应用前原文: %q, %v", backupContent, err)
	}
}

// TestRestoreOnlyRevertsManagedBlock 验证恢复仅影响管理区块并保留区块外新内容。
func TestRestoreOnlyRevertsManagedBlock(t *testing.T) {
	manager, hostsPath := newTestManager(t, "127.0.0.1 localhost\n# preserved\n")
	preview, err := manager.Preview(context.Background(), []domain.HostMapping{{Domain: "worker.example.com", IP: netip.MustParseAddr("104.16.1.2")}})
	if err != nil {
		t.Fatal(err)
	}
	backup, err := manager.Apply(context.Background(), preview)
	if err != nil {
		t.Fatal(err)
	}
	current, _ := os.ReadFile(hostsPath)
	current = append(current, []byte("# external update\n")...)
	if err := os.WriteFile(hostsPath, current, 0o640); err != nil {
		t.Fatal(err)
	}
	restorePreview, err := manager.PreviewRestore(context.Background(), backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Restore(context.Background(), restorePreview); err != nil {
		t.Fatalf("恢复管理区块: %v", err)
	}
	result, _ := os.ReadFile(hostsPath)
	if strings.Contains(string(result), "BEGIN CloudRay") || !strings.Contains(string(result), "# preserved") || !strings.Contains(string(result), "# external update") {
		t.Fatalf("恢复破坏了管理区块外内容: %q", result)
	}
	backups, err := manager.ListBackups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 2 {
		t.Fatalf("恢复前应另存一份当前 Hosts 快照，实际备份数=%d", len(backups))
	}
	latestSnapshot, err := os.ReadFile(backups[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(latestSnapshot), "BEGIN CloudRay") || !strings.Contains(string(latestSnapshot), "# external update") {
		t.Fatalf("恢复前快照未保留恢复前内容: %q", latestSnapshot)
	}
}

// TestListBackupsReturnsNewestFirstAndIgnoresOtherFiles 验证备份列表顺序及文件过滤。
func TestListBackupsReturnsNewestFirstAndIgnoresOtherFiles(t *testing.T) {
	manager, _ := newTestManager(t, "original\n")
	first, err := manager.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manager.backupDir, "unrelated.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	backups, err := manager.ListBackups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 2 || backups[0].ID != second.ID || backups[1].ID != first.ID {
		t.Fatalf("备份列表顺序或过滤错误: %#v", backups)
	}
}

// TestRestoreRetainsManagedAreaWhenBackupHasNone 验证原始备份没有管理区块时安全移除当前区块。
func TestRestoreRetainsManagedAreaWhenBackupHasNone(t *testing.T) {
	manager, hostsPath := newTestManager(t, "original\n")
	preview, err := manager.Preview(context.Background(), []domain.HostMapping{{Domain: "worker.example.com", IP: netip.MustParseAddr("104.16.1.2")}})
	if err != nil {
		t.Fatal(err)
	}
	backup, err := manager.Apply(context.Background(), preview)
	if err != nil {
		t.Fatal(err)
	}
	restorePreview, err := manager.PreviewRestore(context.Background(), backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Restore(context.Background(), restorePreview); err != nil {
		t.Fatal(err)
	}
	result, _ := os.ReadFile(hostsPath)
	if string(result) != "original\n" {
		t.Fatalf("恢复结果不正确: %q", result)
	}
}

// TestRestorePreservesOriginalMissingFinalNewline 确保移除末尾管理区块时恢复原始末尾换行状态。
func TestRestorePreservesOriginalMissingFinalNewline(t *testing.T) {
	manager, hostsPath := newTestManager(t, "original")
	preview, err := manager.Preview(context.Background(), []domain.HostMapping{{Domain: "worker.example.com", IP: netip.MustParseAddr("104.16.1.2")}})
	if err != nil {
		t.Fatal(err)
	}
	backup, err := manager.Apply(context.Background(), preview)
	if err != nil {
		t.Fatal(err)
	}
	restorePreview, err := manager.PreviewRestore(context.Background(), backup.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Restore(context.Background(), restorePreview); err != nil {
		t.Fatal(err)
	}
	result, _ := os.ReadFile(hostsPath)
	if string(result) != "original" {
		t.Fatalf("原有的无末尾换行被改变: %q", result)
	}
}
