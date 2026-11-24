# NetworkHelper-TUI (`nhctl`)

> Cross-platform CLI, interactive TUI, built-in WebUI, and Core daemon/service controller for `NetworkHelper-Core`.

`NetworkHelper-TUI` (`nhctl`) is a zero-CGO single static binary engineered for Linux servers, SSH sessions, macOS terminals, and Windows consoles. It contains no embedded networking or hosts mutation logic and controls `NetworkHelper-Core` strictly through **Control API v1** (over Loopback HTTP+SSE, Unix Domain Sockets, or Windows Named Pipes).

## Features

- **Operating Modes Control**: Switch live between **Hosts Optimize** (fastest-IP hosts acceleration only), **SNI Guard** (anti-SNI blocking only), or **Combined** (both acceleration and anti-SNI blocking) via TUI (`m`), CLI (`nhctl mode`), or built-in WebUI.
- **Core Daemon & OS Service Management**: Discover running `networkhelper-core` instances via `core-endpoint.json`, start/stop background core processes, and install/uninstall OS services (`systemd` on Linux, `launchd` on macOS, Windows Task Scheduler as `SYSTEM` on Windows).
- **Universal Interactive TUI (`nhctl` / `nhctl tui`)**: Menu-driven terminal interface requiring no raw TTY mode (compatible with SSH, tmux, minimal shells, Windows Terminal, and piped automation). Covers rules/groups, live probe progress, Preview-then-Commit hosts diffs, SNI diagnostics, proxy/CA/redirect management, scheduler, doctor, logs, and EN / ZH-CN switching.
- **Built-In Embedded WebUI (`nhctl webui` or `w` inside TUI)**: Self-contained dark/light responsive Web dashboard bound strictly to loopback (`127.0.0.1:35567`), protected with per-session Bearer tokens (`#token=...` -> `sessionStorage`) and Origin/CSRF guards, proxying directly to `NetworkHelper-Core` over HTTP, Unix socket, or Named Pipe.
- **Scriptable CLI (`--json`)**: `status`, `mode`, `sub` (`list`/`add`/`rm`/`sync`/`sync-all`), `ip-update` (`status`/`start`/`stop`/`run`/`config`), `doctor`, `test`, `apply`, `restore`, `core`, `service`, `webui`, `tui`, `version`.
- **Cloud Subscriptions & Scheduled IP-List Auto-Update**: Manage remote HTTP(S) cloud subscription rule sources (with periodic pulling & automatic local apply) and configure scheduled IP-list update attempts within a time window across interactive TUI (`s` / `u`), CLI, and embedded WebUI.
- **Full Multi-Locale Internationalization (i18n)**: Embedded 4-locale catalogs (`en-US`, `zh-CN`, `zh-TW`, `ja-JP`, plus `auto` detection) across the interactive TUI (`g` to cycle & sync with Core), CLI (`--lang`), and embedded WebUI language selector with `Accept-Language` forwarding to Core diagnostics.

## Quick Start

```bash
go build -o bin/nhctl ./cmd/nhctl
./bin/nhctl
./bin/nhctl mode --hosts-optimize=true --sni-guard=true
./bin/nhctl webui --listen 127.0.0.1:35567
./bin/nhctl status --json
```
