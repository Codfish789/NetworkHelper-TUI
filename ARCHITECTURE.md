# NetworkHelper-TUI Architecture

**English** | [简体中文](docs/i18n/zh-CN/ARCHITECTURE.md) | [繁體中文](docs/i18n/zh-TW/ARCHITECTURE.md) | [日本語](docs/i18n/ja-JP/ARCHITECTURE.md)

`NetworkHelper-TUI` (`nhctl`) strictly separates terminal/web presentation, Core lifecycle management, and self-updates from `NetworkHelper-Core`'s data plane.

## Package Layout

```text
cmd/nhctl                     CLI & interactive TUI entrypoint (pre/post-subcommand global flags, human-readable & --json output, 4-shell completions)
   ├─ internal/tui            Interactive menu controller (rules, proxy/SNI, local DNS forwarder, live domain traffic, alerts, WebUI service)
   ├─ internal/webui          Embedded 5-page SPA WebUI + Control API v1 reverse proxy (loopback + RequireAuth: true default, basePath sub-path mounting, HttpOnly cookie sessions, self-signed TLS generator, authenticated POST /webui/restart)
   ├─ internal/coremgr        Core process launcher & cross-platform OS service manager for Core and WebUI (systemd / launchd / Windows Task Scheduler XML)
   ├─ internal/client         Standalone Control API v1 wire client & re-discovering provider (Unix socket / Named Pipe / HTTP+SSE; proxy stats, history, Firefox policy, alerts)
   ├─ internal/updater        Fail-closed GitHub Releases checker & SHA-256 verified atomic binary self-updater
   ├─ internal/safefs         No-follow regular-file readers and bounded filesystem helpers
   ├─ internal/termutil       Terminal ANSI/VT escape-sequence sanitization and formatting helpers
   ├─ internal/i18n           Embedded 4-locale message catalog (en-US, zh-CN, zh-TW, ja-JP)
   └─ internal/buildinfo      Build version (1.10.x), commit, date, and Control API protocol compatibility metadata
```

## Working Principles & Decoupling Guarantee

- **Zero Core Code Coupling & Single-Machine Data Plane**: `NetworkHelper-TUI` never imports `NetworkHelper-Core` Go packages and never mutates `/etc/hosts`, DNS sockets, local MITM/passthrough/forward proxy listeners, or Root CA private keys directly. All operational state lives exclusively inside `NetworkHelper-Core`, with Core data-plane listeners (`proxyListen`, `proxyHttpListen`, `forwardListen` HTTP CONNECT/SOCKS5, `extraPorts`, `loopbackIP`, `dnsServer.listen`) strictly constrained to loopback addresses.
- **Authenticated Local IPC First**: `internal/client` discovers active Core instances from `core-endpoint.json` and prefers OS-authenticated local transports (Unix Domain Sockets with `SO_PEERCRED` / `LOCAL_PEERCRED` verification on Linux/macOS, Windows Named Pipes with `SECURITY_ANONYMOUS` and server Owner SID verification on Windows) before falling back to Loopback HTTP+SSE.
- **Server-Side Credential Isolation & WebUI Security Model**: When serving the embedded WebUI (`127.0.0.1:35567` + ephemeral Bearer token by default), `internal/webui` injects Core Control API secrets server-side on proxied requests so Core credentials are never exposed to browsers. Optional remote WebUI management is gated by `allowLan` + `requireAuth` + optional `trustProxy` + HTTPS TLS (including stdlib ECDSA P-256 generation via `nhctl webui tls-init`), and browser-triggered `POST /webui/restart` / `POST /webui/update/apply` require active authentication.
- **Verified Self-Updates**: `internal/updater` fetches release metadata and `SHA256SUMS.txt` strictly over HTTPS from allowlisted GitHub hosts, validates the binary's SHA-256 digest before atomic replacement, and rejects untrusted redirects or missing checksums.
