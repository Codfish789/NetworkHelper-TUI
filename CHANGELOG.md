# Changelog

## [1.1.0] - 2026-11-24

### Security
- Hardened OS service generation across Linux (`systemd` `%` escaping + newline rejection), macOS (`launchd` XML escaping + modern `launchctl bootstrap/bootout`), and Windows (strict Scheduled Task argument validation + locale-invariant PowerShell query + mutual service detection).
- Replaced raw CLI `--secret` argv flag with `--secret-file` and `NETWORKHELPER_SECRET`; added `--webui-token-file` and `NETWORKHELPER_WEBUI_TOKEN`.
- Hardened built-in WebUI with strict `Content-Security-Policy` (`script-src 'self'`), exact-host `Origin` validation, DNS-rebinding `Host` guard, and single-use SSE tickets (`POST /webui/sse-ticket`) when token auth is enabled.
- Preferred OS-authenticated local IPC (Unix Domain Socket / Windows Named Pipe) when reachable locally; hardened Core binary discovery to reject symlinks.

### Added
- Customizable WebUI configuration (`webui.json`, CLI flags, TUI menu, WebUI Settings view) defaulting to `127.0.0.1:35567` with no token login required by default, and optional LAN binding, Bearer token auth, and TLS.
- Full WebUI feature parity: Custom Rules CRUD + YAML/URL Import/Export, Subscription Edit + Dry-Run Diff Preview + optional SHA-256 pin, Hosts Backup History rollback, Doctor redacted Support Bundle copy, and Audit Trail viewer.
- CLI & TUI support for `backups` (`list`/`restore`), `audit`, and `sub preview`.
- Dynamic Core client provider in WebUI so Core restarts/secret rotations apply immediately without restarting WebUI.
- Hardened GitHub Actions CI/Release workflows (SHA-pinned actions, provenance attestation, `govulncheck`), Dependabot, `CODEOWNERS`, and `CONTRIBUTING.md`.

## [1.0.0-alpha.1] - 2026-11-24

### Added
- Decoupled Control API v1 wire client supporting Loopback HTTP+SSE, Unix Domain Sockets, Windows Named Pipes, and `core-endpoint.json` auto-discovery.
- Operating Modes control (`Hosts Optimize`, `SNI Guard`, and Combined mode) across interactive TUI, CLI (`nhctl mode`), and built-in WebUI.
- Core process launcher and cross-platform OS service manager (Linux `systemd`, macOS `launchd`, Windows Task Scheduler).
- Bilingual (EN / ZH-CN) interactive TUI covering full Core capabilities with real-time job progress.
- Embedded dark/light single-page WebUI with Bearer session authentication, Preview-then-Commit diff workflow, Rules/Groups, Subscriptions, Results/SNI diagnostics, Proxy/CA/Redirect, Scheduler & Scheduled IP-List Auto-Update, Doctor, and live SSE logs.
- Scriptable one-shot CLI commands (`status`, `mode`, `sub`, `ip-update`, `doctor`, `test`, `apply`, `restore`, `core`, `service`) with `--json` output.
- Full 4-locale internationalization (`en-US`, `zh-CN`, `zh-TW`, `ja-JP`) across TUI, CLI, and embedded WebUI with Core `Accept-Language` and `config.language` synchronization.
