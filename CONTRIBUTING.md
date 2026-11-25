# Contributing to NetworkHelper-TUI

## Development Requirements

- Go 1.27+
- Optional: `node` for syntax-checking embedded WebUI static scripts (`internal/webui/static/*.js`)

## Local Verification Checklist

Before opening a pull request or committing:

1. Format all Go sources: `gofmt -s -w .`
2. Run static analysis across OS targets: `go vet ./...`
3. Run the full test suite: `go test -race -cover -count=1 ./...`
4. Verify cross-platform compilation (`make dist` or `.\build.ps1 -Target dist`)
5. Keep all 4 locales (`en-US`, `zh-CN`, `zh-TW`, `ja-JP`) in exact key parity across both `internal/i18n/locales/*.json` and `internal/webui/static/i18n.js`.

## Architecture & Security Principles

- `NetworkHelper-TUI` is strictly decoupled from `NetworkHelper-Core` and communicates exclusively over Control API v1 (HTTP/SSE/IPC).
- Never pass raw secrets on process command lines; prefer `--secret-file` or `NETWORKHELPER_SECRET` / `NETWORKHELPER_WEBUI_TOKEN`.
- Default WebUI listens only on `127.0.0.1` without requiring token authentication, while always enforcing DNS-rebinding `Host` checks, exact-host `Origin` validation, `X-NH-Control: 1` on mutating requests, and strict Content-Security-Policy headers.
