# NetworkHelper-TUI Architecture

`NetworkHelper-TUI` (`nhctl`) strictly separates terminal/web presentation and core lifecycle operations from `NetworkHelper-Core`'s data plane.

```
cmd/nhctl                     CLI & interactive TUI entrypoint (pre/post-subcommand global flags, --json automation)
   ├─ internal/tui            Interactive menu controller (interruptible line reader, live job progress)
   ├─ internal/webui          Embedded SPA WebUI server + Control API v1 reverse proxy (loopback no-auth default, customizable auth/LAN/TLS)
   ├─ internal/coremgr        Core process launcher & cross-platform service manager (systemd/launchd/Windows Task Scheduler XML)
   ├─ internal/i18n           4-locale message catalog (en-US, zh-CN, zh-TW, ja-JP)
   ├─ internal/buildinfo      Version and protocol compatibility metadata
   └─ internal/client         Standalone Control API v1 wire client & dynamic re-discovering provider (HTTP/SSE + Unix socket + Named Pipe)
```

## Decoupling Guarantee
`NetworkHelper-TUI` never imports `NetworkHelper-Core` Go packages and never touches `/etc/hosts`, DNS sockets, or CA private keys directly. All operational state lives exclusively inside `NetworkHelper-Core`.
