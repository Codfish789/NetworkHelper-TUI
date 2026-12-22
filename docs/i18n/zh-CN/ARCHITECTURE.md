# NetworkHelper-TUI 架构设计

[English](../../../ARCHITECTURE.md) | **简体中文** | [繁體中文](../zh-TW/ARCHITECTURE.md) | [日本語](../ja-JP/ARCHITECTURE.md)

`NetworkHelper-TUI`（`nhctl`）将终端/Web 呈现层、Core 生命周期管理与自更新机制，与 `NetworkHelper-Core` 的数据平面严格分离。

## 包结构

```text
cmd/nhctl                     CLI 与交互式 TUI 入口（支持子命令前/后全局选项、--json 自动化输出）
   ├─ internal/tui            交互式菜单控制器（可中断行读取器、实时任务进度展示）
   ├─ internal/webui          内置 SPA WebUI 服务器 + Control API v1 反向代理（默认本地回环并启用 RequireAuth: true 令牌鉴权，支持自定义鉴权/LAN/TLS/反向代理）
   ├─ internal/coremgr        Core 进程启动器与跨平台系统服务管理器（systemd / launchd / Windows 任务计划程序 XML）
   ├─ internal/client         独立的 Control API v1 协议客户端与自动重发现提供器（Unix 域套接字 / 命名管道 / HTTP+SSE）
   ├─ internal/updater        故障关闭式 GitHub Releases 检查器与经 SHA-256 校验的原子二进制自更新器
   ├─ internal/safefs         不跟随符号链接的常规文件读取器与有界文件系统辅助工具
   ├─ internal/termutil       终端 ANSI/VT 转义序列清洗与格式化辅助工具
   ├─ internal/i18n           嵌入式 4 语言消息目录（en-US、zh-CN、zh-TW、ja-JP）
   └─ internal/buildinfo      构建版本、提交哈希、构建日期及 Control API 协议兼容性元数据
```

## 工作原理与解耦保证

- **零 Core 代码耦合**：`NetworkHelper-TUI` 从不导入 `NetworkHelper-Core` 的 Go 包，也从不直接修改 `/etc/hosts`、操作 DNS 套接字、监听本地 MITM 代理端口或触碰根 CA 私钥。所有运行状态均独占保存在 `NetworkHelper-Core` 内部。
- **优先使用经操作系统认证的本地 IPC**：`internal/client` 通过 `core-endpoint.json` 发现活跃的 Core 实例，并优先采用经操作系统认证的本地传输通道（Linux/macOS 上带 `SO_PEERCRED` / `LOCAL_PEERCRED` 校验的 Unix 域套接字；Windows 上带 `SECURITY_ANONYMOUS` 及服务端所有者 SID 校验的 Windows 命名管道），仅在不可用时回退至本地回环 HTTP+SSE。
- **服务端凭据隔离**：提供内置 WebUI 服务时，`internal/webui` 会在服务端为反向代理请求注入 Core Control API 密钥，确保 Core 凭据绝不会暴露给浏览器。
- **经校验的自更新**：`internal/updater` 严格通过 HTTPS 从白名单允许的 GitHub 主机获取版本元数据与 `SHA256SUMS.txt`，在原子替换可执行文件前校验其 SHA-256 摘要，并拒绝不可信的重定向或缺失的校验和。
