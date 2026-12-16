# 构建与发布

本文说明 GitHub Actions 自动检查和发布 CloudRay 的流程。工作流位于 `.github/workflows/build.yml`。

## 自动检查和构建

向 `main` 推送、创建或更新 Pull Request，或在 GitHub Actions 页面手动运行 `Build and release`，会依次执行：

1. 在 Ubuntu 上运行 `go vet ./...` 和 `go test ./...`。
2. 在目标平台原生 runner 上构建 macOS Intel、macOS Apple Silicon 和 Windows x64 版本。
3. 将可执行文件作为 Actions artifact 保存 14 天。

Windows 构建使用 MSYS2 UCRT64 提供的 GCC，因为 Fyne 桌面应用需要 CGO 工具链。macOS 版本分别在 Intel 和 Apple Silicon runner 上原生构建。

## 发布 GitHub Release

发布流程需要推送语义化版本标签，例如：

```sh
# 创建并推送版本标签，触发自动构建和 GitHub Release。
git tag v1.0.0
git push origin v1.0.0
```

标签触发同一套测试与平台构建；全部成功后，Actions 自动创建 GitHub Release，并附上以下文件：

- `CloudRay-darwin-amd64`
- `CloudRay-darwin-arm64`
- `CloudRay-windows-amd64.exe`

当前附件是未签名的可执行文件，不是安装包。macOS 发布尚未配置 Developer ID 签名和公证；Windows ARM64 尚未纳入工作流，因为本项目的 Fyne/CGO 原生构建链还没有在该平台验证。不得将自动构建成功等同于平台完整验收。

## 本机验证

在目标系统下载对应附件后，先检查操作系统的安全提示，再启动应用。Hosts 应用、备份与恢复必须在隔离环境或明确授权的测试机器上验证；CI 不会修改真实 Hosts。

本地执行与 CI 相同的 Go 检查：

```sh
# 在本机运行与 CI 相同的静态检查和单元测试。
go vet ./...
go test ./...
```
