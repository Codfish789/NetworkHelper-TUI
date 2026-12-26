# NetworkHelper-TUI 架构设计

[English](../../../ARCHITECTURE.md) | **简体中文** | [繁體中文](../zh-TW/ARCHITECTURE.md) | [日本語](../ja-JP/ARCHITECTURE.md)

`NetworkHelper-TUI`（`nhctl`）将终端/Web 呈现层、Core 生命周期管理与自更新机制，与 `NetworkHelper-Core` 的数据平面严格分离。

## 包结构

```text
cmd/nhctl                     CLI 与交互式 TUI 入口（支持子命令前/后全局选项、人类可读与 --json 输出、4 种 Shell 补全）
   ├─ internal/tui            交互式菜单控制器（规则、代理/SNI、本地 DNS 转发器、实时域名流量、告警、WebUI 服务）
   ├─ internal/webui          内置 5 页 SPA WebUI + Control API v1 反向代理（默认本地回环 + RequireAuth: true，内置自签 TLS 生成器与鉴权 POST /webui/restart）
   ├─ internal/coremgr        Core 进程启动器与 Core/WebUI 跨平台系统服务管理器（systemd / launchd / Windows 任务计划程序 XML）
   ├─ internal/client         独立的 Control API v1 协议客户端与自动重发现提供器（Unix 域套接字 / 命名管道 / HTTP+SSE；代理统计、历史、Firefox 策略、告警）
   ├─ internal/updater        故障关闭式 GitHub Releases 检查器与经 SHA-256 校验的原子二进制自更新器
   ├─ internal/safefs         不跟随符号链接的常规文件读取器与有界文件系统辅助工具
   ├─ internal/termutil       终端 ANSI/VT 转义序列清洗与格式化辅助工具
   ├─ internal/i18n           嵌入式 4 语言消息目录（en-US、zh-CN、zh-TW、ja-JP）
   └─ internal/buildinfo      构建版本（1.10.x）、提交哈希、构建日期及 Control API 协议兼容性元数据
```

## 工作原理与解耦保证

- **零 Core 代码耦合与单机数据平面**：`NetworkHelper-TUI` 从不导入 `NetworkHelper-Core` 的 Go 包，也从不直接修改 `/etc/hosts`、操作 DNS 套接字、监听本地 MITM/passthrough/正向代理端口或触碰根 CA 私钥。所有运行状态均独占保存在 `NetworkHelper-Core` 内部，Core 数据平面监听地址严格限定为本地回环。
- **优先使用经操作系统认证的本地 IPC**：`internal/client` 通过 `core-endpoint.json` 发现活跃的 Core 实例，并优先采用经操作系统认证的本地传输通道（Linux/macOS 上带 `SO_PEERCRED` / `LOCAL_PEERCRED` 校验的 Unix 域套接字；Windows 上带 `SECURITY_ANONYMOUS` 及服务端所有者 SID 校验的 Windows 命名管道），仅在不可用时回退至本地回环 HTTP+SSE。
- **服务端凭据隔离与 WebUI 安全模型**：提供内置 WebUI 服务时（默认 `127.0.0.1:35567` + 临时 Bearer 令牌），`internal/webui` 会在服务端为反向代理请求注入 Core Control API 密钥，确保 Core 凭据绝不会暴露给浏览器；可选的远程管理需显式配置 `allowLan` + `requireAuth` + 可选 `trustProxy` + HTTPS TLS（含 `nhctl webui tls-init`），且浏览器触发 `POST /webui/restart` / `POST /webui/update/apply` 必须通过鉴权。
- **经校验的自更新**：`internal/updater` 严格通过 HTTPS 从白名单允许的 GitHub 主机获取版本元数据与 `SHA256SUMS.txt`，在原子替换可执行文件前校验其 SHA-256 摘要，并拒绝不可信的重定向或缺失的校验和。
