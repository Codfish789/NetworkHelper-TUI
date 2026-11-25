# Changelog

## [1.2.0] - 2026-11-25

### Security
- Hardened privileged OS service installation: Windows `verifyServiceBinarySafe` now walks the entire ancestor chain checking reparse points, privileged ownership (`SYSTEM`/`Administrators`/`TrustedInstaller`), and full DACL/object-ACE write/delete/ACL-modify permissions; Unix `verifyServiceBinarySafe` enforces `uid == 0` and rejects group/world-writable (`0o022`) binaries and ancestors; `InstallService` no longer searches ambient `PATH`.
- Hardened Windows Task Scheduler XML registration: `opts.DataDir` is locked down with protected `D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)` ACL + `Administrators` owner, and temporary Task XML is created inside that protected directory with `CREATE_NEW` and protected `SY`/`BA` `SECURITY_ATTRIBUTES` (never `%TEMP%`). Removed superseded `BuildWindowsTaskAction`.
- Hardened built-in WebUI while preserving the default `127.0.0.1:35567` no-auth posture:
  - `webui.LoadConfig` now uses symlink-safe bounded reads with `DisallowUnknownFields()` and trailing-token rejection; `nhctl webui` / `nhctl tui` fail closed (exit `2`) on corrupt `webui.json`.
  - Enforced strict `sameHostOrigin` scheme parity (`http` vs `https` matching `r.TLS != nil`) and rejected userinfo/path/query/fragment in `Origin`; enforced `Sec-Fetch-Site` across all HTTP methods (including `GET`/`HEAD`) under `/api/v1/*` and `/webui/*`.
  - Added path-traversal / encoded dot-segment rejection on `/api/v1/*`, `IdleTimeout`, `MaxHeaderBytes`, `http.MaxBytesReader`, non-SSE read deadlines, reusable `ReverseProxy` stripping `Upgrade`/`Forwarded`/`X-Real-IP`/`Sec-Fetch-*`, printable-ASCII static token enforcement, and unauthenticated protection against clearing pre-saved static tokens or TLS paths.
  - Restricted `POST /webui/sse-ticket` to auth-enabled sessions and created Windows `webui.json` temp files with protected `SECURITY_ATTRIBUTES` at creation time (plus parent-directory `fsync` on Unix).
- Hardened `nhctl` CLI argument parsing: rejected `--webui-token-file`/`NETWORKHELPER_WEBUI_TOKEN` conflicts without `--webui-auth`, rejected triple-dash flags, `--help=false`, flag-like missing values, negative `audit --limit`, and multiline secrets; preserved `--` boundaries and interspersed subcommand boolean flags.
- Added terminal ANSI/control-sequence sanitization (`sanitizeTerminalText`) for remote Core strings printed in TUI, and bounded file reads for rule imports and endpoint descriptors.

### Fixed & Improved
- Refactored `client.Provider.Current()` to run re-discovery outside `p.mu` under a singleflight guard so concurrent WebUI requests never head-of-line block.
- Hardened Windows Named Pipe client overlapped I/O (`nil` synchronous `done` pointer, preserved bytes on timeout/cancel, trimmed pipe paths, sentinel pre-epoch deadlines) and added strict Unix socket path validation.
- Fixed `Client.do` / `ExportRulesYAML` to detect oversized response truncation explicitly and reject non-`2xx` (including `3xx`) responses; fixed `Client.StreamEvents` to validate `Content-Type`, flush trailing events on EOF, and return `io.ErrUnexpectedEOF` on unexpected server close.
- Fixed `coremgr.StartDetached` zombie leakage and early-crash detection via a background reaper goroutine and PID-matched `core-endpoint.json` readiness polling; switched Windows `ResolveSystemBinary` to `windows.GetSystemDirectory()`; checked `Chmod`/`Sync` errors on Linux/macOS service installers and summarized macOS `launchctl print` status.
- Fixed `tui.New(Options{})` nil-client panic by defaulting to a managed `client.Provider`, fixed `runResolverBench`/`runHealthCheck` terminal job status checks, and made TUI line-reader delivery context-cancellable.
- Improved embedded WebUI SPA resilience: cursor/instance-ID reset on Core restart/`resync_required`, exponential backoff reconnect even on `/webui/sse-ticket` errors, `navSeq`/`AbortController` tab switching, form-edit preservation across background SSE refreshes, inline Sign-In recovery CTA, 2-step guidance for LAN/TLS settings while auth is disabled, and ARIA landmarks.
- Added Root CA Rotation (`nhctl ca`, TUI menu, WebUI Proxy/CA view), Linux Port-443 Redirect & Cloudflare Edge Pool WebUI cards, `signatureValid` badge in subscription preview, rule `staticIPs`/`note` inputs, TUI Audit viewer & YAML export, and `build.ps1` `try/finally` environment restoration.
- Expanded CI/Release workflows to 3-OS pre-release verification, `gofmt -s`, and Windows-tag `govulncheck`.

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
