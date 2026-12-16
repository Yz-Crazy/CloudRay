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

GitHub Actions runs the test suite and builds executables for macOS Intel and Windows x64. Push a `v*` version tag to create a GitHub Release. The Apple Silicon executable is built in a separate workflow and added to the same release. macOS binaries are unsigned and not notarized, and Windows ARM64 builds are pending verification. See the [build and release guide](docs/build.md) for details.

To run from source, install Go 1.23 or later and the platform toolchain required by Fyne desktop builds, including a C compiler.

```sh
go run .
```

Example: build natively on Windows with PowerShell and GCC available:

```powershell
$env:CGO_ENABLED = "1"
New-Item -ItemType Directory -Force dist | Out-Null
go build -o dist\cloudray.exe .
```

Run the executable:

```powershell
.\dist\cloudray.exe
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
