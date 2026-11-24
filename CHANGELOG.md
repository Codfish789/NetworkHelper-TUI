# Changelog

## [1.0.0-alpha.1] - 2026-11-24

### Added
- Decoupled Control API v1 wire client supporting Loopback HTTP+SSE, Unix Domain Sockets, Windows Named Pipes, and `core-endpoint.json` auto-discovery.
- Operating Modes control (`Hosts Optimize`, `SNI Guard`, and Combined mode) across interactive TUI, CLI (`nhctl mode`), and built-in WebUI.
- Core process launcher and cross-platform OS service manager (Linux `systemd`, macOS `launchd`, Windows Task Scheduler).
- Bilingual (EN / ZH-CN) interactive TUI covering full Core capabilities with real-time job progress.
- Embedded dark/light single-page WebUI with Bearer session authentication, Preview-then-Commit diff workflow, Rules/Groups, Subscriptions, Results/SNI diagnostics, Proxy/CA/Redirect, Scheduler & Scheduled IP-List Auto-Update, Doctor, and live SSE logs.
- Scriptable one-shot CLI commands (`status`, `mode`, `sub`, `ip-update`, `doctor`, `test`, `apply`, `restore`, `core`, `service`) with `--json` output.
- Full 4-locale internationalization (`en-US`, `zh-CN`, `zh-TW`, `ja-JP`) across TUI, CLI, and embedded WebUI with Core `Accept-Language` and `config.language` synchronization.
