# NetworkHelper-TUI (`nhctl`)

> Cross-platform CLI, interactive TUI, built-in WebUI, and Core daemon/service controller for `NetworkHelper-Core`.

`NetworkHelper-TUI` (`nhctl`) is a zero-CGO single static binary engineered for Linux servers, SSH sessions, macOS terminals, and Windows consoles. It contains no embedded networking or hosts mutation logic and controls `NetworkHelper-Core` strictly through **Control API v1** (preferring OS-authenticated Unix Domain Sockets / Windows Named Pipes when reachable locally, with Loopback HTTP+SSE fallback).

## Features

- **Operating Modes Control**: Switch live between **Hosts Optimize** (fastest-IP hosts acceleration only), **SNI Guard** (anti-SNI blocking only), or **Combined** (both acceleration and anti-SNI blocking) via TUI (`m`), CLI (`nhctl mode`), or built-in WebUI.
- **Core Daemon & OS Service Management**: Discover running `networkhelper-core` instances via `core-endpoint.json`, start/stop background core processes, and install/uninstall OS services (`systemd` on Linux, `launchd` on macOS, Windows Task Scheduler as `SYSTEM` on Windows) with strict argument validation and mutual conflict detection.
- **Universal Interactive TUI (`nhctl` / `nhctl tui`)**: Menu-driven terminal interface requiring no raw TTY mode (compatible with SSH, tmux, minimal shells, Windows Terminal, and piped automation). Covers rules/groups, live probe progress, Preview-then-Commit hosts diffs, historical hosts backup rollback, SNI diagnostics, proxy/CA/redirect management, scheduler, doctor, logs, WebUI configuration, and 4-locale language switching.
- **Built-In Embedded WebUI (`nhctl webui` or `w` inside TUI)**: Self-contained dark/light responsive SPA dashboard.
  - **Default posture**: Listens strictly on `127.0.0.1:35567` (loopback only) and **does not require token login by default**.
  - **Fully customizable**: Configure listen address, optional LAN binding (`--allow-lan`, which requires `--webui-auth`), optional Bearer token authentication (`--webui-auth` with static custom token `>=16` chars or ephemeral session token and single-use SSE tickets), and optional TLS (`--webui-tls-cert` / `--webui-tls-key`) via `webui.json`, CLI flags, TUI (`w`), or the WebUI **Settings** page.
  - **Always-on browser protections**: Strict `Content-Security-Policy` (`script-src 'self'`), `Cache-Control: no-store`, DNS-rebinding `Host` guard, exact-host `Origin` validation, `Sec-Fetch-Site` Fetch Metadata checks, and `X-NH-Control: 1` on mutating requests.
  - **Full operational parity**: Operating modes, Hosts backup rollback, full Custom Rules CRUD + YAML/URL Import/Export, Cloud Subscriptions edit/dry-run preview/SHA-256 pinning, DNS resolver benchmark, Proxy & Root CA controls, Scheduler & IP Auto-Update, Doctor + redacted Support Bundle, Live Logs + Audit Trail, and WebUI Settings.
- **Scriptable CLI (`--json`)**: `status`, `mode`, `sub` (`list`/`add`/`preview`/`rm`/`sync`/`sync-all`), `ip-update` (`status`/`start`/`stop`/`run`/`config`), `doctor`, `test`, `apply`, `restore`, `backups` (`list`/`restore`), `audit`, `core`, `service`, `webui`, `tui`, `version`.
- **Full Multi-Locale Internationalization (i18n)**: Embedded 4-locale catalogs (`en-US`, `zh-CN`, `zh-TW`, `ja-JP`, plus `auto` detection) across the interactive TUI (`g` to cycle & sync with Core), CLI (`--lang`), and embedded WebUI language selector with `Accept-Language` forwarding to Core diagnostics.

## Quick Start

```bash
go build -o bin/nhctl ./cmd/nhctl
./bin/nhctl
./bin/nhctl mode --hosts-optimize=true --sni-guard=true
./bin/nhctl --webui-listen 127.0.0.1:35567 webui
./bin/nhctl --webui-auth webui
./bin/nhctl status --json
```
