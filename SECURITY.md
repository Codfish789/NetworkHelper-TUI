# Security Policy

- Built-in WebUI binds strictly to loopback (`127.0.0.1` / `::1` / `localhost`) by default and requires a cryptographically random per-session Bearer token delivered via URL fragment (`#token=...`), immediately stripped from browser history.
- Mutating WebUI API requests enforce loopback `Origin`/`Host` validation and `X-NH-Control: 1`.
- Core endpoint secrets read from `core-endpoint.json` are never exposed to unauthenticated WebUI clients.
- Remote administration should always use SSH port forwarding (`ssh -L 35567:127.0.0.1:35567 user@host`).
