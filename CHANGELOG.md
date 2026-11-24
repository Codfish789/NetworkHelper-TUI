# Changelog

## [1.1.0] - 2026-11-24

### Security
- Fixed Windows Named Pipe client overlapped I/O cancellation safety (`activeIO` WaitGroup + blocking `GetOverlappedResult` + `SECURITY_SQOS_PRESENT | SECURITY_ANONYMOUS` + `\\.\pipe\` validation).
- Fixed CLI flag parsing so global flags (such as `--webui-auth`, `--data-dir`, `--json`) are honored both before and after subcommands, unknown flags and invalid booleans fail closed (exit 2), and `--help`/`--version` exit 0.
- Hardened built-in WebUI while preserving the default `127.0.0.1:35567` no-auth posture: `allowLan=true` now requires `requireAuth=true`, custom static tokens require `>=16` characters, unauthenticated `PATCH /webui/config` cannot enable `allowLan` or arbitrary TLS paths, unauthenticated `GET /webui/config` returns minimal metadata when auth is active, `ReverseProxy.Rewrite` rewrites `Host` to Core's loopback target in LAN mode, TLS keypairs load synchronously on `Start()`, `Stop()` cancels SSE streams via `BaseContext`, Windows `webui.json` uses protected SDDL DACLs + atomic `MoveFileExW`, and Fetch Metadata (`Sec-Fetch-Site`) + `Cache-Control: no-store` are enforced.
- Hardened `client.Discover` with OS-gated paths, non-symlink/size checks, loopback URL validation, live reachability preference, disabled ambient HTTP proxies and redirects, and a dynamic re-discovering `client.Provider`.
- Hardened OS service generation across Linux (`systemd` `%` & `$` escaping + `RuntimeDirectory`), macOS (`launchd` XML escaping + `Umask`/`ExitTimeOut` + `bootout` settle wait), and Windows (Task Scheduler XML with `PT0S` unlimited runtime, battery operation, `RestartOnFailure`, and checked `/Run`).
- Replaced raw CLI `--secret` argv flag with `--secret-file` (regular non-symlink non-empty file <= 16 KiB) and `NETWORKHELPER_SECRET`; added `--webui-token-file` and `NETWORKHELPER_WEBUI_TOKEN`.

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
