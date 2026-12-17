# CloudRay

**Find a Cloudflare IPv4 address that performs well on your current network, then safely update Hosts for your Workers custom domain—with your confirmation.**

[简体中文](README.md) · [Development specification and implementation plan](docs/development-spec.md)

CloudRay is a local desktop app. It retrieves Cloudflare's official IPv4 ranges, tests candidate IPs against the domains you configure, and ranks results separately for each domain. You can select an address, preview the Hosts changes, and confirm before applying them. CloudRay backs up Hosts before applying changes and lets you preview and restore its managed section from a backup.

> Results reflect only this computer, network, and test session. Cloudflare uses Anycast; a Hosts mapping does not guarantee a fixed data center or faster performance across networks and over time.

## Features

- Configure multiple Workers custom domains and rank each domain independently.
- Fetch Cloudflare's official IPv4 ranges and add custom IPv4 candidates.
- Run a TCP port 443 check followed by repeated HTTPS probes, preserving the original domain for TLS certificate verification and the HTTP Host header.
- Review success rate, P50/P95 latency, TTFB, jitter, and failure details; cancel a running test.
- Require at least 10 test records for a formal ranking. Five-attempt quick previews are marked as insufficient and cannot be selected or applied to Hosts.
- Select the best eligible IP by default after the first formal run, while preserving a saved manual selection in later runs.
- Preview and back up Hosts before applying changes; edit only CloudRay's marked section and preview restoration from a backup.
- Request system authorization only when a Hosts operation needs elevated write access; the whole app does not run as an administrator.

## How to use

1. Launch CloudRay and enter one Workers custom domain per line in **Workers domains**.
2. Optionally enter one custom IPv4 address per line in **Custom IPv4**. CloudRay fetches the official address ranges automatically.
3. Choose the number of attempts and start testing. Five attempts are for a quick preview; 10 or more can produce a formal ranking.
4. Review the results table and select an eligible candidate, or choose **Use best IP**. Select only one IP per domain.
5. Choose **Preview and apply Hosts**, review the diff, and confirm. To restore, select a backup, review the restore preview, and confirm.

Hosts changes affect a system file. Review each preview carefully and approve an authorization prompt only when you intend to perform that operation. Test and Hosts results depend on the current network and system environment.

## Build and run

Choose the matching download from [GitHub Releases](https://github.com/Yz-Crazy/CloudRay/releases).

- **macOS** — Choose the file ending in `macos-amd64.zip` for Intel or `macos-arm64.zip` for Apple Silicon. Unzip it, drag `CloudRay.app` to Applications, then double-click to launch. macOS may block the first launch because the app lacks Developer ID signing and notarization.
- **Windows x64** — Download the file ending in `windows-amd64.exe` and double-click it. The release executable includes the app icon and starts without a console window.

A separate workflow adds the Apple Silicon archive to the release. Windows ARM64 builds are pending verification. See the [build and release guide](docs/build.md) for details.

## Build from source

Download and extract **Source code (zip)** from a GitHub release, or clone the repository. Install Go 1.23 or later and open a terminal in the directory containing `go.mod`. The first build needs internet access to download dependencies. Local builds require no Git tags or GitHub Actions runs.

### macOS

Install the Xcode Command Line Tools with `xcode-select --install` if needed. Check the chip or processor in **About This Mac** and run the matching command.

```sh
# Apple Silicon（M 系列芯片 / M-series chips）
bash scripts/build/package-macos.sh arm64

# Intel 处理器 / Intel processors
bash scripts/build/package-macos.sh amd64
```

Extract `CloudRay-dev-macos-arm64.zip` or `CloudRay-dev-macos-amd64.zip` in `dist/` and double-click `CloudRay.app`. Source archives for `v1.0.1` and earlier do not include this script.

### Windows x64

Install Go and MSYS2. Before the first build, open the **MSYS2 UCRT64** terminal and install the build tools.

```sh
# 首次安装构建工具。Install GCC and Binutils once.
pacman -S --needed mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-binutils
```

Double-click `scripts\build\package-windows.bat` or run the following command in **Command Prompt (CMD)** from the source root.

```bat
rem 打包桌面程序。Build the Windows x64 app with its icon.
scripts\build\package-windows.bat
```

Double-click `dist\CloudRay-dev-windows-amd64.exe` to launch the app. If you installed MSYS2 in a custom directory, add its `ucrt64\bin` directory to your Windows `PATH` and reopen the terminal.

### Run from source

Once the platform tools are installed, you can launch the development build without packaging it.

```sh
# 在仓库根目录直接启动开发版。Run the development build from the repository root.
go run .
```

## Data and privacy

CloudRay stores its configuration and Hosts backups in a `CloudRay` folder under the current user's configuration directory. Testing requires network access to retrieve Cloudflare's official IPv4 ranges and send probes to the configured domains. CloudRay does not upload Hosts backups or configuration files.

## Platform verification

- macOS: The user has confirmed that Hosts backup, apply, and restore work in a real test.
- Windows: Platform authorization support is implemented; a native build, GUI launch, and UAC-authorized Hosts test are still pending.
- Windows ARM64 and the other Mac architecture: Full platform acceptance has not yet been recorded.

Hosts operations modify a system file. Test them in an isolated environment or on a test machine where you have explicitly authorized the change.

## Developer checks

```sh
gofmt -w .
go vet ./...
go test ./...
```

See the [development specification](docs/development-spec.md) for detailed design constraints, scoring rules, and acceptance criteria.
