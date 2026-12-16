# 构建与发布

本文说明 GitHub Actions 自动检查与发布流程，以及 Apple Silicon 版本的独立发布方式。

## 自动检查和构建

向 `main` 推送、创建或更新 Pull Request，或在 GitHub Actions 页面手动运行 `Build and release`，会依次执行：

1. 在 Ubuntu 上运行 `go vet ./...` 和 `go test ./...`。
2. 在目标平台原生 runner 上构建 macOS Intel 和 Windows x64 版本。
3. 将可执行文件作为 Actions artifact 保存 14 天。

Windows 构建使用 MSYS2 UCRT64 提供的 GCC，因为 Fyne 桌面应用需要 CGO 工具链。

## 发布 GitHub Release

发布流程需要推送语义化版本标签，例如：

```sh
# 创建并推送版本标签，触发自动构建和 GitHub Release。
git tag v1.0.0
git push origin v1.0.0
```

标签触发同一套测试与平台构建。通过后，Actions 自动创建 GitHub Release，并上传以下文件：

- `CloudRay-darwin-amd64`
- `CloudRay-windows-amd64.exe`

当前附件为可执行文件。macOS 产物尚未配置 Developer ID 签名和公证。Windows ARM64 的 Fyne/CGO 构建链仍待验证。

## 单独发布 Apple Silicon 版本

1. 将工作流推送到仓库默认分支，按上面的步骤推送版本标签，等待这个标签的 GitHub Release 创建完成。
2. 在 **Actions → Publish macOS Apple Silicon → Run workflow** 中输入同一个标签，例如 `v1.0.0`。
3. 工作流会在 `macos-15-intel` 上检出该标签，交叉编译并检查 ARM64 架构，再将 `CloudRay-darwin-arm64` 添加到同一个 Release。已有同名附件时，上传会报错并保留已有文件。

也可以在装有 Go 和 Xcode 命令行工具的 Mac 上，从对应版本标签的源码目录运行以下命令，然后通过 GitHub Releases 页面上传生成的文件：

```sh
# 使用 macOS SDK 构建 ARM64 可执行文件，并检查产物架构。
mkdir -p dist
sdk_path=$(xcrun --sdk macosx --show-sdk-path) && \
  SDKROOT="$sdk_path" CC=clang CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 \
  go build -trimpath -o dist/CloudRay-darwin-arm64 . && \
  lipo dist/CloudRay-darwin-arm64 -verify_arch arm64
```

Apple Silicon 的 GUI 启动和 Hosts 授权流程仍需在实际的 Apple Silicon Mac 上验收。

## 本机验证

在目标系统下载对应附件后，先检查操作系统的安全提示，再启动应用。Hosts 应用、备份与恢复必须在隔离环境或明确授权的测试机器上验证；CI 不会修改真实 Hosts。

本地执行与 CI 相同的 Go 检查：

```sh
# 在本机运行与 CI 相同的静态检查和单元测试。
go vet ./...
go test ./...
```
