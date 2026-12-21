# NetworkHelper-TUI (`nhctl`)

**English** | [简体中文](docs/i18n/zh-CN/README.md) | [繁體中文](docs/i18n/zh-TW/README.md) | [日本語](docs/i18n/ja-JP/README.md)

## Overview

`NetworkHelper-TUI` (`nhctl`) is the cross-platform CLI, interactive TUI, built-in WebUI, and Core daemon/service controller for `NetworkHelper-Core`. It compiles as a single zero-CGO static binary (`CGO_ENABLED=0`) for Linux, macOS, and Windows.

## Working Principles

- **Strict Control Plane Decoupling**: `nhctl` contains no embedded DNS, hosts, proxy, or CA implementation and never imports `NetworkHelper-Core` Go packages. All state and privileged network operations live in `NetworkHelper-Core`, accessed strictly over **Control API v1** (preferring OS-authenticated Unix Domain Sockets with `SO_PEERCRED` / `LOCAL_PEERCRED` peer UID verification on Linux/macOS or Windows Named Pipes with server Owner SID verification on Windows, with Loopback HTTP+SSE fallback).
- **Embedded WebUI Reverse Proxy**: Serves an embedded single-page dashboard and proxies Control API v1 requests to Core while keeping Core credentials server-side.
  - Binds `127.0.0.1:35567` by default with Bearer token authentication enabled (auto-generating a 192-bit ephemeral session token delivered via `#token=...` in the printed launch URL; opt out on loopback only via `--webui-auth=false`).
  - Supports customizable listen address (`--webui-listen`), optional non-loopback LAN binding (`--allow-lan`, which requires `--webui-auth`), Bearer token authentication (`--webui-auth` with a static token `>= 16` chars or ephemeral session token plus short-lived single-use SSE tickets), and TLS (`--webui-tls-cert` / `--webui-tls-key`).
  - Always enforces strict `Content-Security-Policy` (`script-src 'self'`), `Host` DNS-rebinding checks, exact-host `Origin` validation, `Sec-Fetch-Site` Fetch Metadata checks, and `X-NH-Control: 1` on mutating requests.
- **Core Lifecycle & Verified Self-Update**: Discovers running `NetworkHelper-Core` instances via `core-endpoint.json`, starts/stops background Core daemons, manages OS services (`systemd`, `launchd`, Windows Task Scheduler running as `SYSTEM`) with hardened binary/directory ownership and ACL checks, and performs fail-closed SHA-256 (`SHA256SUMS.txt`) verified HTTPS self-updates against allowlisted GitHub release hosts (`nhctl update`).

## Usage

### Interactive TUI

Launch the menu-driven terminal UI (requires no raw TTY mode; works over SSH, `tmux`, minimal terminals, and Windows Terminal):

```bash
./nhctl
# or explicitly:
./nhctl tui
```

Supports 4 embedded locales (`en-US`, `zh-CN`, `zh-TW`, `ja-JP`, plus `auto` detection) via `--lang` or in-TUI `g` switching.

### CLI Commands & Automation (`--json`)

Every operational command supports `--json` for scripting and accepts global flags before or after the subcommand. Control secrets are never passed via raw CLI arguments; provide them through `--secret-file <path>` or `NETWORKHELPER_SECRET`.

| Group | Commands |
| :--- | :--- |
| **Status & Modes** | `status`, `mode`, `version` |
| **Optimization & Hosts** | `test`, `apply`, `hosts`, `restore`, `backups` |
| **Rules & Subscriptions** | `rules`, `sub` |
| **Proxy, CA & CDN Pools** | `proxy`, `redirect`, `ca`, `cf` |
| **Automation & Schedules** | `scheduler`, `ip-update`, `speed-test` |
| **Diagnostics & Telemetry** | `resolvers`, `health`, `doctor`, `logs`, `support-bundle`, `audit` |
| **Runtime, WebUI & Updates** | `core`, `service`, `webui`, `update` |

Common examples:

```bash
# Inspect Core status in JSON with explicit locale and secret file
./nhctl --lang en-US --secret-file /path/to/secret status --json

# Switch operating modes and probe/apply hosts optimization
./nhctl mode --hosts-optimize=true --sni-guard=true
./nhctl test --fresh
./nhctl apply --speed

# Manage system hosts, rules, subscriptions, proxy, CA, and CDN pools
./nhctl hosts status
./nhctl hosts add 104.16.0.1 example.com
./nhctl backups list
./nhctl restore
./nhctl rules list
./nhctl sub sync-all --apply
./nhctl proxy status
./nhctl redirect status
./nhctl ca status
./nhctl cf custom --provider bunny set 185.152.64.1

# Control schedules, speed tests, diagnostics, and live logs
./nhctl scheduler status
./nhctl ip-update status
./nhctl speed-test status
./nhctl health
./nhctl doctor
./nhctl resolvers bench
./nhctl logs --min-level warn -f
./nhctl support-bundle > bundle.json
./nhctl audit --limit 50

# Manage Core daemon, OS service, and SHA-256 verified self-updates
./nhctl core start
./nhctl service status
./nhctl update check
./nhctl update apply --yes
```

On Windows PowerShell, set `NETWORKHELPER_SECRET` via `$env:NETWORKHELPER_SECRET` or pass `--secret-file`.

#### CLI Exit Codes

| Exit Code | Meaning |
| :--- | :--- |
| `0` | Command succeeded. Read-only status queries (such as `nhctl ip-update status`) exit `0` even when a historical `lastError` is recorded. |
| `1` | Operation, API, or connection failure — including a failed `nhctl ip-update run` attempt (non-empty `lastError`), a busy job conflict (`409`), Core connection errors, or diagnostic/health failures. Structured output (such as `--json`) is still emitted to `stdout`, while explanatory error details are written to `stderr`. |
| `2` | Invalid flags, unexpected arguments, or local configuration/secret input errors. |

### Built-in WebUI

Start the embedded WebUI on default loopback (`127.0.0.1:35567`, authenticated with an auto-generated ephemeral Bearer session token):

```bash
./nhctl webui
```

Use a custom static Bearer token on loopback or bind to LAN with TLS (`--allow-lan` requires `--webui-auth`):

```bash
# Loopback with a custom static Bearer token (or pass --webui-auth=false to opt out on loopback)
./nhctl --webui-listen 127.0.0.1:35567 --webui-token-file /path/to/webui.token webui

# LAN access with Bearer token auth and HTTPS TLS
./nhctl --webui-listen 0.0.0.0:35567 --allow-lan --webui-auth \
  --webui-token-file /path/to/webui.token \
  --webui-tls-cert /path/to/cert.pem \
  --webui-tls-key /path/to/key.pem \
  webui
```

For remote Linux/macOS servers, prefer keeping the WebUI bound to loopback and connecting over an SSH tunnel:

```bash
ssh -L 35567:127.0.0.1:35567 user@remote-host
```

## Building from Source

### Prerequisites

- **Go 1.27+** (`CGO_ENABLED=0`)
- **Node.js 22+** (optional, for WebUI JavaScript syntax, 4-locale i18n parity, and contract tests)

### Linux / macOS

```bash
make build
make vet
make test
make dist
```

### Windows (PowerShell)

```powershell
.\build.ps1 -Target build
.\build.ps1 -Target vet
.\build.ps1 -Target test
.\build.ps1 -Target dist
```

### WebUI Static JS Contract Tests

```bash
node --test internal/webui/webui_static_test.mjs
```

## Documentation & License

- [Architecture](ARCHITECTURE.md)
- [Security Policy](SECURITY.md)
- Licensed under the **MIT + NO CLAUDE License** (`MITNC-1.0` / `LicenseRef-MITNC-1.0`) — see [LICENSE](LICENSE).
