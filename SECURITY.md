# Security Policy

**English** | [简体中文](docs/i18n/zh-CN/SECURITY.md) | [繁體中文](docs/i18n/zh-TW/SECURITY.md) | [日本語](docs/i18n/ja-JP/SECURITY.md)

## Supported Versions

| Version | Supported |
| :--- | :---: |
| `1.10.x` | Yes |

## Reporting a Vulnerability

Please report security vulnerabilities privately via GitHub Security Advisories on this repository rather than opening a public issue. Include reproduction steps, affected OS/version, and potential impact. We aim to acknowledge reports within 48 hours and publish fixes promptly after verification.

## Security Architecture & Guarantees

- **Single-Machine Loopback Data-Plane Boundary**:
  - Core data-plane listeners (`proxyListen`, `proxyHttpListen`, `forwardListen` HTTP CONNECT/SOCKS5, `extraPorts`, `loopbackIP`, and `dnsServer.listen`) are validated strictly as loopback-only addresses in both `nhctl` CLI/TUI/WebUI and `NetworkHelper-Core`.
  - When `passthrough` SNI mode is selected, TLS ClientHello fragmentation occurs without MITM decryption, eliminating the need to trust a local Root CA.
- **WebUI Binding, TLS & Authentication**:
  - By default, the built-in WebUI binds strictly to loopback (`127.0.0.1:35567`) and requires Bearer token authentication (`requireAuth: true`, auto-generating a 192-bit ephemeral session token delivered via the launch URL fragment `#token=...`). Disabling authentication on loopback (`--webui-auth=false` or `requireAuth: false`) is an explicit opt-in that emits a startup warning when proxying to Core and blocks sensitive browser mutations (`POST /webui/restart`, `POST /webui/update/apply`, LAN/TLS/token changes) with `403 FORBIDDEN_UNAUTH_CHANGE`.
  - Listen address, non-loopback LAN binding (`allowLan`, which requires `requireAuth`), loopback reverse-proxy trust (`trustProxy`), sub-path mounting (`basePath` / `X-Forwarded-Prefix`, strictly validated against `^/[A-Za-z0-9/_-]{1,64}$`), `HttpOnly; SameSite=Strict` cookie sessions (`POST /webui/login` / `POST /webui/logout`, bounded 64-session in-memory store with 24h TTL and rate limiting), Bearer token authentication (`requireAuth`), and HTTPS TLS certificates can be configured via `webui.json`, `nhctl webui config`, CLI flags, TUI, or the WebUI Settings page.
  - `nhctl webui tls-init` generates an ECDSA P-256 self-signed certificate and private key using Go stdlib only, rejecting symlinks/reparse points and enforcing `0600` permissions (Unix) or owner/SYSTEM/Administrators DACL (Windows) on `webui-key.pem`.
  - Invalid or unknown-field `webui.json` files fail closed (exit `2`) when launching `nhctl webui` / `nhctl tui` so security settings are never silently downgraded.
  - When authentication is enabled, browser SSE connections exchange their Bearer token via `POST /webui/sse-ticket` for a short-lived single-use ticket (`30s`) rather than passing long-lived secrets in query strings.
- **Always-On Browser & Cross-Origin Defenses**:
  - Responses set strict `Content-Security-Policy` (`script-src 'self'`, `frame-ancestors 'none'`, `form-action 'self'`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, and `Referrer-Policy: no-referrer`.
  - DNS-rebinding `Host` validation rejects non-loopback `Host` headers whenever `allowLan` is false.
  - All `/api/v1/*` and `/webui/*` endpoints enforce exact scheme + host `Origin` matching, `Sec-Fetch-Site` verification on all methods (including `GET`/`HEAD`), path-traversal rejection, `Cache-Control: no-store`, and `X-NH-Control: 1` on mutating requests.
- **Secret & IPC Handling**:
  - Control secrets and alert delivery tokens are never accepted as raw CLI arguments (`argv`) or echoed in API JSON snapshots; use `--secret-file` / `--webui-token-file` / `--token-file` (regular non-symlink single-line files) or `NETWORKHELPER_SECRET` / `NETWORKHELPER_WEBUI_TOKEN`.
  - `NetworkHelper-Core` secrets discovered from `core-endpoint.json` are injected server-side by the WebUI proxy and never exposed to browsers.
  - The API client uses OS-authenticated local IPC (Unix Domain Socket with `SO_PEERCRED` / `LOCAL_PEERCRED` peer UID verification or Windows Named Pipe with `SECURITY_ANONYMOUS` and server Owner SID verification) authoritatively whenever an IPC endpoint is configured or discovered, without silently downgrading to TCP.
- **OS Service & Self-Update Hardening**:
  - `InstallService` verifies binary and full ancestor ownership and ACLs/permissions (Windows `SYSTEM`/`Administrators`/`TrustedInstaller` + non-reparse + DACL/object-ACE checks; Unix `uid == 0` + non-`0o022`), refuses ambient `PATH`, writes Windows Task XML inside a protected `SY`/`BA`-only directory, and validates/escapes all service descriptors.
  - `nhctl update` enforces HTTPS to allowlisted GitHub release hosts and fail-closed SHA-256 verification against `SHA256SUMS.txt` before replacing the executable.
- Remote administration over untrusted networks should prefer SSH port forwarding (`ssh -L 35567:127.0.0.1:35567 user@host`) or enable both `--webui-auth` and TLS (`--webui-tls-cert` / `--webui-tls-key`).
