# NetworkHelper-TUI (`nhctl`)

**English** | [简体中文](docs/i18n/zh-CN/README.md) | [繁體中文](docs/i18n/zh-TW/README.md) | [日本語](docs/i18n/ja-JP/README.md)

## Overview

`NetworkHelper-TUI` (`nhctl`) is the cross-platform CLI, interactive TUI, built-in WebUI, and Core daemon/service controller for `NetworkHelper-Core`. It compiles as a single zero-CGO static binary (`CGO_ENABLED=0`) for Linux, macOS, and Windows.

## Working Principles

- **Strict Control Plane Decoupling & Single-Machine Data Plane**: `nhctl` contains no embedded DNS, hosts, proxy, or CA implementation and never imports `NetworkHelper-Core` Go packages. All state and privileged network operations live in `NetworkHelper-Core`, accessed strictly over **Control API v1** (preferring OS-authenticated Unix Domain Sockets with `SO_PEERCRED` / `LOCAL_PEERCRED` peer UID verification on Linux/macOS or Windows Named Pipes with server Owner SID verification on Windows, with Loopback HTTP+SSE fallback). Core's data-plane listeners (`proxyListen`, `proxyHttpListen`, `forwardListen` HTTP CONNECT/SOCKS5, `extraPorts`, `loopbackIP`, and `dnsServer.listen`) are strictly loopback-only for single-machine acceleration, supporting `ech` (native TLS 1.3 RFC 9460 Encrypted Client Hello), `passthrough` (zero-MITM ClientHello fragmentation), `fragment`, `auto`, `random`, `empty`, and `real` SNI modes.
- **Embedded WebUI Reverse Proxy**: Serves an embedded 5-page single-page dashboard (`Home`, `Rules`, `Proxy`, `Activity`, `Settings`) and proxies Control API v1 requests to Core while keeping Core credentials server-side.
  - Binds `127.0.0.1:35567` by default with Bearer token authentication enabled (`requireAuth: true`, auto-generating a 192-bit ephemeral session token delivered via `#token=...` in the printed launch URL; opt out on loopback only via `--webui-auth=false`).
  - Supports customizable listen address (`--webui-listen`), optional non-loopback LAN binding (`--allow-lan`, which requires `--webui-auth`), loopback reverse-proxy header trust (`--webui-trust-proxy`), reverse-proxy sub-path mounting (`--webui-base-path` / `basePath` / `X-Forwarded-Prefix`), `HttpOnly; SameSite=Strict` cookie login sessions (`POST /webui/login`, `POST /webui/logout`) alongside Bearer token authentication (`--webui-auth` with a static token `>= 16` chars or ephemeral session token plus short-lived single-use SSE tickets), HTTPS TLS (`--webui-tls-cert` / `--webui-tls-key` or `nhctl webui tls-init` self-signed ECDSA P-256 cert generation), persistent config (`nhctl webui config`), OS service management (`nhctl webui service`), and authenticated self-restart (`POST /webui/restart`).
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
| **Status, Modes & Config** | `status`, `mode`, `config`, `version` |
| **Optimization & Hosts** | `test`, `preview`, `apply`, `hosts`, `restore`, `backups`, `state` |
| **Rules & Subscriptions** | `rules` (`list`/`toggle`/`group`/`add`/`patch`/`rm`/`reset`/`import`/`export`), `sub` (`list`/`add`/`edit`/`toggle`/`preview`/`rm`/`sync`/`sync-all`) |
| **Proxy, CA & CDN Pools** | `proxy` (`status`/`start`/`stop`/`restart`/`sni-mode`/`upstreams`/`sni-cache`/`stats`), `redirect`, `ca` (`status`/`install`/`remove`/`rotate`/`bundle`/`firefox`/`git`/`devtools`), `cf` (8 built-in CDN providers + custom) |
| **Automation & Alerts** | `scheduler`, `ip-update`, `speed-test`, `alerts` (`status`/`set`/`test`) |
| **Diagnostics & Telemetry** | `diagnose`, `history`, `dns` (`resolve`/`cache`/`server`/`system`), `net` (`interfaces`), `resolvers`, `health`, `doctor`, `logs`, `jobs`, `metrics`, `support-bundle`, `audit` |
| **Runtime, WebUI & Updates** | `core`, `service`, `webui` (`service`/`config`/`tls-init`), `update`, `completion` |

Common examples:

```bash
# Inspect Core status in JSON with explicit locale and secret file
./nhctl --lang en-US --secret-file /path/to/secret status --json

# Switch operating modes, SNI strategies (passthrough/fragment/auto), and probe/apply hosts optimization
./nhctl mode --hosts-optimize=true --sni-guard=true --sni-mode passthrough
./nhctl config set forwardListen 127.0.0.1:10808
./nhctl config set extraPorts 8443,9443
./nhctl config set blockQuic true
./nhctl test --fresh
./nhctl apply --speed

# Manage system hosts, rules, subscriptions, proxy stats, CA, and 8+ CDN pools
./nhctl hosts status
./nhctl hosts add 104.16.0.1 example.com
./nhctl backups list
./nhctl restore
./nhctl rules list
./nhctl rules patch github --sni-mode fragment --prefer-family ipv4
./nhctl sub edit my-sub --interval 7200 --auto-apply true
./nhctl sub sync-all --apply
./nhctl proxy status
./nhctl proxy stats --limit 20
./nhctl redirect status
./nhctl ca status
./nhctl cf custom --provider google-gfe set 142.250.190.46

# Control schedules, speed tests, diagnostics, history, alerts, and live logs
./nhctl scheduler status
./nhctl ip-update status
./nhctl speed-test status
./nhctl diagnose github.com
./nhctl history --limit 20
./nhctl alerts status
./nhctl alerts test
./nhctl health
./nhctl doctor
./nhctl resolvers bench
./nhctl logs --min-level warn -f
./nhctl support-bundle > bundle.json
./nhctl audit --limit 50

# Manage Core daemon, OS service, WebUI config/TLS, and SHA-256 verified self-updates
./nhctl core start
./nhctl service status
./nhctl webui tls-init --hosts 127.0.0.1,localhost
./nhctl webui config show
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

### Editing rules and moving settings

- Use `nhctl rules list --json` to read the rules `version`. For example, `nhctl rules patch github --expected-version 42 --tls-check inherit` clears the TLS override if the version is still 42. In the TUI rules menu, enter `tls` and then `1 inherit` for rule 1. Explicit `true` and `false` are also supported.
- In the WebUI, put each `re:` expression on a separate line. The CLI and TUI accept comma-separated patterns, preserving RE2 repetitions such as `{1,3}`. Escape a literal separator as `\,`.
- WebUI presets are local to a browser, mount path and Core data directory. Fully selected groups are saved by name, partial selections by rule ID. Names are case-sensitive. Applying a preset replaces the enabled set in one versioned operation. Partial matches require confirmation and zero matches leave all rules unchanged.
- WebUI and Desktop exchange version 1 JSON backups. Review the counts before restoring. Supported Core settings, user rules and subscriptions are applied in sequence. A supplied preset list replaces local presets. Credentials and local UI preferences stay on the target. If a step fails, earlier successful changes remain.
- Use a matching Core build for `POST /api/v1/rules/restore`. All custom rules in a backup are saved as one versioned batch. A conflict stops the restore. Earlier settings changes remain in effect. The backup file limit is 5 MiB.
- Restoring mappings removes managed hosts entries and dynamic mappings. The proxy, DNS and scheduler have separate controls. Exiting a non-persistent session stops only the local Core it started. With unchanged credentials, mount and TLS mode, an in-process WebUI restart preserves browser sessions.

### Built-in WebUI

Start the embedded WebUI on default loopback (`127.0.0.1:35567`, authenticated with an auto-generated ephemeral Bearer session token):

```bash
./nhctl webui
```

Use a custom static Bearer token on loopback or bind to LAN with TLS (`--allow-lan` requires `--webui-auth`):

```bash
# Loopback with a custom static Bearer token (or pass --webui-auth=false to opt out on loopback)
./nhctl --webui-listen 127.0.0.1:35567 --webui-token-file /path/to/webui.token webui

# Generate a self-signed ECDSA P-256 TLS cert & 0600 private key for WebUI HTTPS
./nhctl webui tls-init --out-dir ./tls --hosts 127.0.0.1,localhost,192.168.1.10

# LAN access with Bearer token auth and HTTPS TLS
./nhctl --webui-listen 0.0.0.0:35567 --allow-lan --webui-auth \
  --webui-token-file /path/to/webui.token \
  --webui-tls-cert ./tls/webui-cert.pem \
  --webui-tls-key ./tls/webui-key.pem \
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
