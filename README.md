# CloudRay

**根据当前网络，为你的 Workers 自定义域名测选 Cloudflare IPv4，并在确认后安全更新 Hosts。**

[English](README.en.md) · [开发规格与实施计划](docs/development-spec.md)

CloudRay 是一款本地桌面工具。它获取 Cloudflare 官方 IPv4 网段，针对你配置的域名测试候选 IP，并按域名展示质量排名。你可以选择候选地址，预览 Hosts 变更，在确认后应用；应用前会备份 Hosts，也可以选择备份恢复 CloudRay 管理的部分。

> 测速结果只反映本机、本次网络和测试时间的表现。Cloudflare 使用 Anycast，Hosts 映射不保证固定到某个数据中心，也不保证在所有网络或时段都能加速。

## 功能

- 同时配置多个 Workers 自定义域名，并分别测速和排名。
- 获取 Cloudflare 官方 IPv4 候选，并可添加自定义 IPv4 地址。
- 通过 TCP 443 初筛后进行 HTTPS 多轮测试；保留原域名的 TLS 证书校验和 HTTP Host。
- 查看成功率、P50/P95 延迟、TTFB、抖动和失败信息；测试可取消。
- 正式排名默认要求至少 10 条测试记录；5 次快速预览会标记为样本不足，不能用于选优或应用 Hosts。
- 首次正式排名后默认选择最佳合格 IP；之后保留已保存的手动选择。
- 应用 Hosts 前展示差异并备份；只管理 CloudRay 标记区块，支持预览并恢复备份。
- 仅在 Hosts 操作需要写权限时请求系统授权，不以管理员身份运行整个应用。

## 使用

1. 启动 CloudRay，在“Workers 域名”中每行填写一个自定义域名。
2. 如需测试额外地址，在“自定义 IPv4”中每行填写一个 IPv4 地址；官方地址池会自动获取。
3. 选择采样次数并开始测速。5 次用于快速预览；10 次及以上可用于正式排名。
4. 在结果表中查看并选择合格候选，或点击“采用最佳 IP”。每个域名只选择一个地址。
5. 点击“预览并应用 Hosts”，检查差异并明确确认。恢复时选择备份，检查恢复预览后再确认。

Hosts 修改涉及系统文件。请仔细检查预览；如系统请求管理员授权，只在你确认要执行该操作时批准。测速和 Hosts 修改结果依赖当前网络及系统环境。

## 构建与运行

在 [GitHub Releases](https://github.com/Yz-Crazy/CloudRay/releases) 中按平台选择附件。

- **macOS**：Intel 选择 `macos-amd64.zip` 结尾的文件，Apple Silicon 选择 `macos-arm64.zip`。解压后将 `CloudRay.app` 拖到“应用程序”，双击启动。应用未经 Developer ID 签名和公证，系统可能阻止首次打开。
- **Windows x64**：下载以 `windows-amd64.exe` 结尾的文件，双击启动。发布版内嵌图标，启动时不打开控制台。

Apple Silicon 附件由独立工作流补发，Windows ARM64 构建仍待验证。详见[构建与发布指南](docs/build.md)。

## 从源码打包

下载并解压 GitHub Release 中的 **Source code (zip)**，或克隆仓库。安装 Go 1.23 或更高版本，在包含 `go.mod` 的目录打开终端。首次构建需要联网下载依赖。本地打包无需创建 Git 标签或运行 GitHub Actions。

### macOS

安装 Xcode 命令行工具（未安装时运行 `xcode-select --install`）。在“关于本机”中查看芯片或处理器，按机型选择一条命令。

```sh
# Apple Silicon（M 系列芯片）
bash scripts/build/package-macos.sh arm64

# Intel 处理器
bash scripts/build/package-macos.sh amd64
```

在 `dist/` 中解压对应的 `CloudRay-dev-macos-arm64.zip` 或 `CloudRay-dev-macos-amd64.zip`，双击 `CloudRay.app` 启动。`v1.0.1` 及更早版本的源码不含此脚本。

### Windows x64

安装 Go 和 MSYS2。首次打包前，打开 **MSYS2 UCRT64** 终端安装构建工具。

```sh
# 首次打包时安装 GCC 和图标资源编译工具。
pacman -S --needed mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-binutils
```

双击 `scripts\build\package-windows.bat`，或在源码根目录打开 **命令提示符（CMD）** 执行以下命令。

```bat
rem 打包带图标的 Windows x64 桌面程序。
scripts\build\package-windows.bat
```

完成后双击 `dist\CloudRay-dev-windows-amd64.exe` 启动。如果 MSYS2 安装在自定义目录，请将其 `ucrt64\bin` 加入 Windows 的 `PATH`，再重新打开终端。

### 直接运行源码

装好对应平台的工具链后，也可以跳过打包，直接启动开发版。

```sh
# 在仓库根目录直接启动开发版。
go run .
```

## 数据与隐私

CloudRay 将配置和 Hosts 备份保存在本机用户配置目录下的 `CloudRay` 文件夹中。测速需要联网获取 Cloudflare 官方 IPv4 网段，并向配置的域名发起请求；Hosts 备份和配置不会由 CloudRay 上传。

## 平台验证状态

- macOS：用户已确认 Hosts 备份、应用和恢复流程通过实际测试。
- Windows：平台授权实现已接入，仍需在 Windows 本机验证构建、GUI 启动及 UAC 下的 Hosts 操作。
- Windows ARM64 和不同 Mac 架构：尚无完整的平台验收记录。

测试平台上的 Hosts 操作会修改系统文件；请在隔离环境或明确授权的测试机器上验证。

## 开发者检查

```sh
gofmt -w .
go vet ./...
go test ./...
```

更详细的设计约束、评分规则和验收计划见[开发规格](docs/development-spec.md)。
