# 构建与发布

本文说明 GitHub Actions 的发布流程，以及如何在本机生成带“穿云”图标的桌面应用。

## 自动检查和构建

向 `main` 推送、创建或更新 Pull Request，或在 GitHub Actions 页面手动运行 `Build and release`，会依次执行：

1. 在 Ubuntu 上运行 `go vet ./...` 和 `go test ./...`。
2. 在目标平台原生 runner 上打包 macOS Intel 应用和 Windows x64 桌面程序。
3. 将 ZIP 和 EXE 分别作为 Actions artifact 保存 14 天。分支和 PR 构建使用 `dev` 作为文件名中的版本标识。

Fyne 窗口使用 `assets/icon.png`。macOS 和 Windows 使用同一张图预生成的 `assets/icon.icns` 和 `assets/icon.ico`，换图时需同步更新三份资源。

## 发布 GitHub Release

在包含新打包脚本的提交上推送语义化版本标签。以下以 `v1.0.2` 为例。

```sh
# 创建并推送版本标签，触发自动构建和 GitHub Release。
git tag v1.0.2
git push origin v1.0.2
```

标签触发同一套测试与平台构建。通过后，Actions 自动创建 GitHub Release，并上传两个附件。

- `CloudRay-v1.0.2-macos-amd64.zip`，解压后双击 `CloudRay.app`。
- `CloudRay-v1.0.2-windows-amd64.exe`，双击直接启动。

macOS 产物未配置 Developer ID 签名和公证，首次打开时可能被系统拦截。Windows ARM64 的 Fyne/CGO 构建链仍待验证。

## 单独发布 Apple Silicon 版本

1. 将工作流推送到仓库默认分支，按上面的步骤推送版本标签，等待这个标签的 GitHub Release 创建完成。
2. 在 **Actions → Publish macOS Apple Silicon → Run workflow** 中输入同一个标签，例如 `v1.0.2`。工作流从该标签读取打包脚本，旧标签不包含这个脚本。
3. 工作流在 `macos-15-intel` 上交叉编译并检查 ARM64 架构，再将 `CloudRay-v1.0.2-macos-arm64.zip` 添加到同一个 Release。已有同名附件时，上传会报错并保留已有文件。

## 本机打包

在装有 Go 和 Xcode 命令行工具的 Mac 上，从仓库根目录按需执行。省略版本标签会生成 `dev` 包，应用版本为 `0.0.0`。脚本用 `lipo` 检查架构，用 `ditto` 打包并保留执行权限。

```sh
# 生成 Intel 和 Apple Silicon 的 ZIP，输出到 dist/。
bash scripts/build/package-macos.sh amd64
bash scripts/build/package-macos.sh arm64
```

Windows x64 的本地构建和 CI 共用 `scripts\build\package-windows.bat`。按 [README 的 Windows x64 说明](../README.md#windows-x64) 安装 Go、MSYS2 UCRT64 的 GCC 和 Binutils。双击批处理文件，或在源码根目录的 CMD 中执行以下命令。

```bat
rem 将 Windows x64 程序输出到 dist 目录。
scripts\build\package-windows.bat
```

脚本调用 `windres` 嵌入图标，以 `windowsgui` 模式生成 `dist\CloudRay-dev-windows-amd64.exe`。如果源码根目录已有 `icon_windows_amd64.syso`，脚本会停止以免覆盖。标签构建时 CI 会将文件名中的 `dev` 替换为版本标签。

## 本机验证

在目标系统检查应用图标、双击启动和窗口显示。Apple Silicon 的 GUI 和授权流程仍需在真机上验收。Windows 还需确认启动时没有控制台、UAC 授权正常。Hosts 应用、备份与恢复必须在隔离环境或明确授权的测试机器上验证，CI 不会修改真实 Hosts。

本地执行与 CI 相同的 Go 检查：

```sh
# 在本机运行与 CI 相同的静态检查和单元测试。
go vet ./...
go test ./...
```
