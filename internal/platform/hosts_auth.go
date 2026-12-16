// 文件职责：通过独立提权助手执行 Hosts 写入，并校验请求快照与目标路径。
package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cloudray/internal/domain"
	"cloudray/internal/hosts"
)

type hostsHelperRequest struct {
	Operation    string               `json:"operation"`           // 需要执行的 Hosts 操作。
	ExpectedHash string               `json:"expected_hash"`       // 展示预览时原文件的 SHA-256。
	Mappings     []domain.HostMapping `json:"mappings,omitempty"`  // 应用操作中的域名映射。
	BackupID     string               `json:"backup_id,omitempty"` // 恢复操作使用的备份标识。
}

type hostsHelperResponse struct {
	Error  string            `json:"error,omitempty"`  // 助手操作失败原因。
	Backup *hosts.BackupInfo `json:"backup,omitempty"` // 成功应用时创建的备份信息。
}

// ApplyHosts 先尝试普通权限写入，确实权限不足时才请求系统授权。
func ApplyHosts(ctx context.Context, manager *hosts.Manager, configDir string, mappings []domain.HostMapping, preview hosts.ChangePreview) (hosts.BackupInfo, error) {
	backup, err := manager.Apply(ctx, preview)
	if err == nil {
		return backup, nil
	}
	if !errors.Is(err, os.ErrPermission) {
		return hosts.BackupInfo{}, err
	}
	response, helperErr := requestHostsHelper(ctx, configDir, hostsHelperRequest{
		Operation: "apply", ExpectedHash: hex.EncodeToString(preview.OriginalHash[:]), Mappings: mappings,
	})
	if helperErr != nil {
		return hosts.BackupInfo{}, fmt.Errorf("Hosts 写入需要授权，助手执行失败: %w（普通权限错误：%v）", helperErr, err)
	}
	if response.Backup == nil {
		return hosts.BackupInfo{}, errors.New("Hosts 授权助手未返回备份信息")
	}
	return *response.Backup, nil
}

// RestoreHosts 先尝试普通权限恢复，确实权限不足时才请求系统授权。
func RestoreHosts(ctx context.Context, manager *hosts.Manager, configDir, backupID string, preview hosts.ChangePreview) error {
	err := manager.Restore(ctx, preview)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	_, helperErr := requestHostsHelper(ctx, configDir, hostsHelperRequest{
		Operation: "restore", ExpectedHash: hex.EncodeToString(preview.OriginalHash[:]), BackupID: backupID,
	})
	if helperErr != nil {
		return fmt.Errorf("Hosts 恢复需要授权，助手执行失败: %w（普通权限错误：%v）", helperErr, err)
	}
	return nil
}

// HandleHostsHelper 执行由操作系统授权启动的最小 Hosts 操作进程。
func HandleHostsHelper(requestPath string) error {
	responsePath := requestPath + ".result"
	response := hostsHelperResponse{}
	err := performHostsHelper(requestPath, &response)
	if err != nil {
		response.Error = err.Error()
	}
	encoded, marshalErr := json.Marshal(response)
	if marshalErr != nil {
		return fmt.Errorf("编码授权助手结果: %w", marshalErr)
	}
	resultFile, marshalErr := os.CreateTemp(filepath.Dir(responsePath), ".cloudray-hosts-result-*.tmp")
	if marshalErr != nil {
		return fmt.Errorf("创建授权助手结果文件: %w", marshalErr)
	}
	temporaryPath := resultFile.Name()
	defer os.Remove(temporaryPath)
	if marshalErr = resultFile.Chmod(0o644); marshalErr == nil {
		_, marshalErr = resultFile.Write(encoded)
	}
	if closeErr := resultFile.Close(); marshalErr == nil {
		marshalErr = closeErr
	}
	if marshalErr == nil {
		marshalErr = os.Rename(temporaryPath, responsePath)
	}
	if marshalErr != nil {
		return fmt.Errorf("写入授权助手结果: %w", marshalErr)
	}
	return err
}

// performHostsHelper 重新生成并校验预览，绝不接受助手请求中的任意 Hosts 文件内容。
func performHostsHelper(requestPath string, response *hostsHelperResponse) error {
	requestDirectory := filepath.Clean(filepath.Dir(requestPath))
	requestName := filepath.Base(requestPath)
	if filepath.Base(requestDirectory) != "CloudRay" || !strings.HasPrefix(requestName, ".cloudray-hosts-request-") || !strings.HasSuffix(requestName, ".json") {
		return errors.New("Hosts 助手请求路径无效")
	}
	directoryInfo, err := os.Lstat(requestDirectory)
	if err != nil {
		return fmt.Errorf("检查 Hosts 助手请求目录: %w", err)
	}
	if !directoryInfo.IsDir() {
		return errors.New("Hosts 助手请求目录必须是普通目录")
	}
	requestInfo, err := os.Lstat(requestPath)
	if err != nil {
		return fmt.Errorf("检查 Hosts 助手请求: %w", err)
	}
	if !requestInfo.Mode().IsRegular() {
		return errors.New("Hosts 助手请求必须是普通文件")
	}
	requestFile, err := os.Open(requestPath)
	if err != nil {
		return fmt.Errorf("读取 Hosts 助手请求: %w", err)
	}
	defer requestFile.Close()
	var request hostsHelperRequest
	decoder := json.NewDecoder(io.LimitReader(requestFile, 1<<20))
	if err := decoder.Decode(&request); err != nil {
		return fmt.Errorf("解析 Hosts 助手请求: %w", err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("Hosts 助手请求包含多余数据")
	}
	if request.Operation != "apply" && request.Operation != "restore" {
		return errors.New("Hosts 助手操作类型无效")
	}
	hostsPath, err := HostsPath()
	if err != nil {
		return err
	}
	backupDirectory := filepath.Join(requestDirectory, "hosts-backups")
	if backupInfo, statErr := os.Lstat(backupDirectory); statErr == nil && !backupInfo.IsDir() {
		return errors.New("Hosts 备份路径不是普通目录")
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("检查 Hosts 备份目录: %w", statErr)
	}
	manager, err := hosts.NewManager(hostsPath, backupDirectory)
	if err != nil {
		return err
	}
	var preview hosts.ChangePreview
	if request.Operation == "apply" {
		if len(request.Mappings) == 0 || request.BackupID != "" {
			return errors.New("Hosts 助手应用请求字段无效")
		}
		for _, mapping := range request.Mappings {
			if err := validateHelperMapping(mapping); err != nil {
				return err
			}
		}
		preview, err = manager.Preview(context.Background(), request.Mappings)
	} else {
		if request.BackupID == "" || len(request.Mappings) != 0 {
			return errors.New("Hosts 助手恢复请求字段无效")
		}
		preview, err = manager.PreviewRestore(context.Background(), request.BackupID)
	}
	if err != nil {
		return err
	}
	if !matchesHash(preview.OriginalHash, request.ExpectedHash) {
		return errors.New("Hosts 文件在确认后已变化，请重新预览并确认")
	}
	if request.Operation == "apply" {
		backup, err := manager.Apply(context.Background(), preview)
		if err != nil {
			return err
		}
		response.Backup = &backup
		return nil
	}
	return manager.Restore(context.Background(), preview)
}

// requestHostsHelper 保存一次性请求并启动系统授权对话框。
func requestHostsHelper(ctx context.Context, configDir string, request hostsHelperRequest) (hostsHelperResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return hostsHelperResponse{}, fmt.Errorf("准备授权请求目录: %w", err)
	}
	requestFile, err := os.CreateTemp(configDir, ".cloudray-hosts-request-*.json")
	if err != nil {
		return hostsHelperResponse{}, fmt.Errorf("创建授权请求: %w", err)
	}
	requestPath := requestFile.Name()
	responsePath := requestPath + ".result"
	defer os.Remove(requestPath)
	defer os.Remove(responsePath)
	if err := requestFile.Chmod(0o600); err != nil {
		_ = requestFile.Close()
		return hostsHelperResponse{}, fmt.Errorf("保护授权请求: %w", err)
	}
	if err := json.NewEncoder(requestFile).Encode(request); err != nil {
		_ = requestFile.Close()
		return hostsHelperResponse{}, fmt.Errorf("写入授权请求: %w", err)
	}
	if err := requestFile.Close(); err != nil {
		return hostsHelperResponse{}, fmt.Errorf("关闭授权请求: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return hostsHelperResponse{}, fmt.Errorf("定位 CloudRay 程序: %w", err)
	}
	if err := startElevated(ctx, executable, requestPath); err != nil {
		return hostsHelperResponse{}, err
	}
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return hostsHelperResponse{}, err
		}
		if content, err := os.ReadFile(responsePath); err == nil {
			var response hostsHelperResponse
			if err := json.Unmarshal(content, &response); err != nil {
				return hostsHelperResponse{}, fmt.Errorf("解析授权助手结果: %w", err)
			}
			if response.Error != "" {
				return response, errors.New(response.Error)
			}
			return response, nil
		}
		select {
		case <-ctx.Done():
			return hostsHelperResponse{}, ctx.Err()
		case <-poll.C:
		}
	}
}

// validateHelperMapping 确保授权助手只接受格式正确的 IPv4 映射。
func validateHelperMapping(mapping domain.HostMapping) error {
	if !mapping.IP.IsValid() || !mapping.IP.Is4() || mapping.Domain == "" {
		return errors.New("Hosts 助手映射中的 IPv4 地址或域名无效")
	}
	return nil
}

// matchesHash 检查提权后重新读取的文件仍与用户确认预览时相同。
func matchesHash(actual [32]byte, expected string) bool {
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size {
		return false
	}
	return string(actual[:]) == string(decoded)
}
