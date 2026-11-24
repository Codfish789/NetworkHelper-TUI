# NetworkHelper-TUI Architecture

`NetworkHelper-TUI` (`nhctl`) strictly separates terminal/web presentation and core lifecycle operations from `NetworkHelper-Core`'s data plane.

```
cmd/nhctl                     CLI & interactive TUI entrypoint
   ├─ internal/tui            Interactive menu controller (zero raw TTY dependency, live SSE progress)
   ├─ internal/webui          Embedded SPA WebUI server + authenticated Control API v1 reverse proxy
   ├─ internal/cli            Scriptable one-shot automation commands (--json support)
   ├─ internal/coremgr        Core process launcher & cross-platform service manager (systemd/launchd/Windows)
   ├─ internal/i18n           Bilingual EN / ZH-CN message catalog
   └─ internal/client         Standalone Control API v1 wire client (HTTP/SSE + Unix socket + Named Pipe)
```

## Decoupling Guarantee
`NetworkHelper-TUI` never imports `NetworkHelper-Core` Go packages and never touches `/etc/hosts`, DNS sockets, or CA private keys directly. All operational state lives exclusively inside `NetworkHelper-Core`.
