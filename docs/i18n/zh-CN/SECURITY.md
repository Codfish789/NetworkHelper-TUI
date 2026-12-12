# 安全策略

[English](../../../SECURITY.md) | **简体中文** | [繁體中文](../zh-TW/SECURITY.md) | [日本語](../ja-JP/SECURITY.md)

## 受支持的版本

| 版本 | 是否支持 |
| :--- | :---: |
| `1.4.x` | 是 |

## 报告安全漏洞

请通过本仓库的 GitHub Security Advisories 私密报告安全漏洞，切勿直接公开提交 Issue。报告中请附带复现步骤、受影响的操作系统/版本以及潜在影响。我们力争在 48 小时内确认收到报告，并在核实后尽快发布修复版本。

## 安全架构与保证

- **WebUI 绑定与身份认证**：
  - 默认情况下，内置 WebUI 严格绑定至本地回环地址（`127.0.0.1:35567`）并要求 Bearer 令牌认证（自动生成 192 位临时会话令牌并通过启动 URL 片段 `#token=...` 传递）。在本地回环关闭认证（`--webui-auth=false` 或 `requireAuth: false`）属于显式降级选项，代理至 Core 时会输出启动警告并限制未认证状态下的配置修改。
  - 可通过 `webui.json`、CLI 参数、TUI 或 WebUI 设置页面配置监听地址、非回环局域网绑定（`allowLan`，必须同时启用 `requireAuth`）、Bearer 令牌认证（`requireAuth`，支持长度 `>= 16` 个可打印 ASCII 字符的静态令牌或临时会话令牌）以及 HTTPS TLS 证书。
  - 当启动 `nhctl webui` / `nhctl tui` 时，若 `webui.json` 格式无效或包含未知字段，程序将执行故障关闭（以退出码 `2` 终止），确保安全配置绝不会被静默降级。
  - 启用认证后，浏览器建立 SSE 连接时会先通过 `POST /webui/sse-ticket` 使用 Bearer 令牌换取短时效一次性票据（`30s`），避免在查询字符串中传递长期有效的密钥。
- **始终开启的浏览器与跨源防护**：
  - 所有响应均设置严格的 `Content-Security-Policy`（`script-src 'self'`、`frame-ancestors 'none'`、`form-action 'self'`）、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY` 以及 `Referrer-Policy: no-referrer`。
  - 当 `allowLan` 为 false 时，DNS 重绑定 `Host` 校验将拒绝一切非回环的 `Host` 请求头。
  - 所有 `/api/v1/*` 与 `/webui/*` 端点均强制执行精确协议+主机的 `Origin` 匹配、覆盖全部方法（含 `GET`/`HEAD`）的 `Sec-Fetch-Site` 校验、路径遍历拒绝、`Cache-Control: no-store`，以及针对变更类请求的 `X-NH-Control: 1` 校验。
- **密钥与 IPC 处理**：
  - 控制密钥绝不通过原始 CLI 参数（`argv`）接收；请使用 `--secret-file` / `--webui-token-file`（非符号链接的单行常规文件）或环境变量 `NETWORKHELPER_SECRET` / `NETWORKHELPER_WEBUI_TOKEN`。
  - 从 `core-endpoint.json` 发现的 `NetworkHelper-Core` 密钥由 WebUI 代理在服务端注入，绝不暴露给浏览器。
  - 只要配置或发现了本地 IPC 端点，API 客户端即权威使用经操作系统认证的本地 IPC（带 `SO_PEERCRED` / `LOCAL_PEERCRED` 对端 UID 校验的 Unix 域套接字，或带 `SECURITY_ANONYMOUS` 与服务端所有者 SID 校验的 Windows 命名管道），绝不静默降级至 TCP。
- **操作系统服务与自更新加固**：
  - `InstallService` 会校验可执行文件及全部祖先目录的所有权与 ACL/权限（Windows 上校验 `SYSTEM`/`Administrators`/`TrustedInstaller`、非重解析点以及 DACL/对象 ACE；Unix 上校验 `uid == 0` 且无 `0o022` 组/其他写权限），拒绝依赖环境 `PATH`，在仅限 `SY`/`BA` 访问的受保护目录中写入 Windows 任务 XML，并对所有服务描述符进行校验与转义。
  - `nhctl update` 强制通过 HTTPS 访问白名单 GitHub Release 主机，并在替换可执行文件前对照 `SHA256SUMS.txt` 执行故障关闭式 SHA-256 校验。
- 在不可信网络上进行远程管理时，建议优先使用 SSH 端口转发（`ssh -L 35567:127.0.0.1:35567 user@host`），或同时启用 `--webui-auth` 与 TLS（`--webui-tls-cert` / `--webui-tls-key`）。
