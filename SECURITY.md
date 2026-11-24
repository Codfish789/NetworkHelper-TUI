# Security Policy

- **WebUI Binding & Authentication**:
  - By default, the built-in WebUI binds strictly to loopback (`127.0.0.1:35567`) and does not require token-based login for frictionless local usage.
  - Listen address, non-loopback LAN binding (`allowLan`), Bearer token authentication (`requireAuth`, custom static token or ephemeral session token), and HTTPS TLS certificates can all be customized in `webui.json`, CLI flags, TUI, or the WebUI Settings page.
  - When authentication is enabled, browser SSE connections exchange their Bearer token via `POST /webui/sse-ticket` for a short-lived single-use ticket (`30s`) rather than passing long-lived secrets in query strings.
- **Always-On Browser & Cross-Origin Defenses**:
  - All responses set strict `Content-Security-Policy` (`script-src 'self'`, `frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, and `Referrer-Policy: no-referrer`.
  - DNS-rebinding `Host` validation rejects non-loopback `Host` headers whenever `allowLan` is false.
  - All `/api/v1/*` and `/webui/*` endpoints enforce exact-host `Origin` matching (`Origin.Host == Request.Host`) and require `X-NH-Control: 1` on mutating methods.
- **Secret & IPC Handling**:
  - Control secrets are never accepted as raw CLI arguments (`argv`); use `--secret-file` / `--webui-token-file` or `NETWORKHELPER_SECRET` / `NETWORKHELPER_WEBUI_TOKEN`.
  - `NetworkHelper-Core` secrets discovered from `core-endpoint.json` are injected server-side by the WebUI proxy and never exposed to browsers.
  - The API client prefers OS-authenticated local IPC (Unix Domain Socket / Windows Named Pipe) when reachable locally.
- **OS Service Hardening**:
  - Service definitions (`systemd`, `launchd`, Windows Task Scheduler) validate arguments against injection, escape specifiers/XML entities, use absolute OS binary paths, and detect conflicting service installations.
- Remote administration over untrusted networks should prefer SSH port forwarding (`ssh -L 35567:127.0.0.1:35567 user@host`) or enable both `--webui-auth` and TLS (`--webui-tls-cert` / `--webui-tls-key`).
