# NetworkHelper-TUI (`nhctl`)

[English](../../../README.md) | **简体中文** | [繁體中文](../zh-TW/README.md) | [日本語](../ja-JP/README.md)

## 概述

`NetworkHelper-TUI`（`nhctl`）是面向 `NetworkHelper-Core` 的跨平台命令行工具（CLI）、交互式终端界面（TUI）、内置 WebUI 以及 Core 守护进程/系统服务控制器。它编译为单个零 CGO 静态二进制文件（`CGO_ENABLED=0`），支持 Linux、macOS 与 Windows。

## 工作原理

- **严格的控制平面解耦与单机数据平面**：`nhctl` 不包含任何嵌入式 DNS、hosts、代理或 CA 实现，也从不导入 `NetworkHelper-Core` 的 Go 包。所有运行状态与特权网络操作均保留在 `NetworkHelper-Core` 中，严格通过 **Control API v1** 访问（在 Linux/macOS 上优先使用带 `SO_PEERCRED` / `LOCAL_PEERCRED` 对端 UID 校验的 Unix 域套接字，在 Windows 上优先使用带服务端所有者 SID 校验的 Windows 命名管道，不可用时回退至本地回环 HTTP+SSE）。Core 的数据平面监听（`proxyListen`、`proxyHttpListen`、`forwardListen` HTTP CONNECT/SOCKS5、`extraPorts`、`loopbackIP` 与 `dnsServer.listen`）严格限定为单机本地回环，支持 `passthrough`（零 MITM ClientHello 分片）、`fragment`、`auto`、`random`、`empty` 与 `real` SNI 模式。
- **内置 WebUI 反向代理**：提供嵌入式 5 页单页控制台（`首页`、`规则`、`代理`、`活动与诊断`、`设置`），并将 Control API v1 请求反向代理至 Core，同时将 Core 凭据严格保留在服务端。
  - 默认仅绑定 `127.0.0.1:35567` 并启用 Bearer 令牌认证（`requireAuth: true`，自动生成 192 位临时会话令牌并通过启动地址中的 `#token=...` 传递；本地回环仅在显式指定 `--webui-auth=false` 时关闭）。
  - 支持自定义监听地址（`--webui-listen`）、可选的非回环局域网绑定（`--allow-lan`，必须配合 `--webui-auth` 使用）、本地反向代理头信任（`--webui-trust-proxy`）、子路径反代挂载（`--webui-base-path` / `basePath` / `X-Forwarded-Prefix`）、`HttpOnly; SameSite=Strict` Cookie 会话登录（`POST /webui/login` / `POST /webui/logout`）与 Bearer 令牌鉴权、HTTPS TLS（`nhctl webui tls-init` 自签 ECDSA P-256 证书）、持久化配置（`nhctl webui config`）、OS 服务管理（`nhctl webui service`）以及鉴权重启（`POST /webui/restart`）。
  - 始终强制执行严格的 `Content-Security-Policy`（`script-src 'self'`）、`Host` 头 DNS 重绑定校验、精确主机 `Origin` 校验、`Sec-Fetch-Site` Fetch Metadata 校验，以及针对变更类请求的 `X-NH-Control: 1` 请求头校验。
- **Core 生命周期管理与经校验的自更新**：通过 `core-endpoint.json` 发现正在运行的 `NetworkHelper-Core` 实例，启停后台 Core 守护进程，管理操作系统服务（`systemd`、`launchd` 及以 `SYSTEM` 身份运行的 Windows 任务计划程序）并执行强化的二进制/目录所有权与 ACL 校验，同时支持针对白名单 GitHub Release 主机的故障关闭式（fail-closed）SHA-256（`SHA256SUMS.txt`）HTTPS 自更新校验（`nhctl update`）。

## 使用方法

### 交互式 TUI

启动菜单驱动的终端界面（无需原始 TTY 模式，可在 SSH、`tmux`、极简终端及 Windows Terminal 中直接运行）：

```bash
./nhctl
# 或显式指定子命令：
./nhctl tui
```

内置支持 4 种语言环境（`en-US`、`zh-CN`、`zh-TW`、`ja-JP`，以及 `auto` 自动检测），可通过 `--lang` 参数或在 TUI 内按 `g` 实时切换。

### CLI 命令与自动化（`--json`）

所有操作类命令均支持 `--json` 输出以便脚本自动化，且全局选项可置于子命令之前或之后。控制密钥绝不通过原始命令行参数传递；请通过 `--secret-file <path>` 或环境变量 `NETWORKHELPER_SECRET` 提供。

| 分组 | 命令 |
| :--- | :--- |
| **状态、模式与配置** | `status`, `mode`, `config`, `version` |
| **优化与 Hosts** | `test`, `preview`, `apply`, `hosts`, `restore`, `backups`, `state` |
| **规则与订阅** | `rules`（`list`/`toggle`/`group`/`add`/`patch`/`rm`/`reset`/`import`/`export`）, `sub`（`list`/`add`/`edit`/`toggle`/`preview`/`rm`/`sync`/`sync-all`） |
| **代理、CA 与 CDN 节点池** | `proxy`（`status`/`start`/`stop`/`restart`/`sni-mode`/`upstreams`/`sni-cache`/`stats`）, `redirect`, `ca`（`status`/`install`/`remove`/`rotate`/`bundle`/`firefox`/`git`/`devtools`）, `cf`（8 家内置 CDN + 自定义） |
| **自动化与告警** | `scheduler`, `ip-update`, `speed-test`, `alerts`（`status`/`set`/`test`） |
| **诊断与遥测** | `diagnose`, `history`, `dns`（`resolve`/`cache`/`server`/`system`）, `net`（`interfaces`）, `resolvers`, `health`, `doctor`, `logs`, `jobs`, `metrics`, `support-bundle`, `audit` |
| **运行时、WebUI 与更新** | `core`, `service`, `webui`（`service`/`config`/`tls-init`）, `update`, `completion` |

常用示例：

```bash
# 指定语言与密钥文件，以 JSON 格式查看 Core 状态
./nhctl --lang en-US --secret-file /path/to/secret status --json

# 切换运行模式、SNI 策略（passthrough/fragment/auto）并配置回环正向代理与 QUIC 阻断
./nhctl mode --hosts-optimize=true --sni-guard=true --sni-mode passthrough
./nhctl config set forwardListen 127.0.0.1:10808
./nhctl config set extraPorts 8443,9443
./nhctl config set blockQuic true
./nhctl test --fresh
./nhctl apply --speed

# 管理系统 hosts、规则、订阅、代理流量统计、CA 及 8+ CDN 节点池
./nhctl hosts status
./nhctl hosts add 104.16.0.1 example.com
./nhctl backups list
./nhctl restore
./nhctl rules list
./nhctl rules patch github --sni-mode fragment --prefer-family ipv4
./nhctl sub edit my-sub --interval 7200 --auto-apply true
./nhctl sub sync-all --apply
./nhctl proxy status
./nhctl proxy stats --limit 20
./nhctl redirect status
./nhctl ca status
./nhctl cf custom --provider google-gfe set 142.250.190.46

# 管理定时任务、下载测速、单域名诊断、历史趋势、告警与实时日志
./nhctl scheduler status
./nhctl ip-update status
./nhctl speed-test status
./nhctl diagnose github.com
./nhctl history --limit 20
./nhctl alerts status
./nhctl alerts test
./nhctl health
./nhctl doctor
./nhctl resolvers bench
./nhctl logs --min-level warn -f
./nhctl support-bundle > bundle.json
./nhctl audit --limit 50

# 管理 Core 守护进程、系统服务、WebUI 配置/TLS 与经 SHA-256 校验的自更新
./nhctl core start
./nhctl service status
./nhctl webui tls-init --hosts 127.0.0.1,localhost
./nhctl webui config show
./nhctl update check
./nhctl update apply --yes
```

在 Windows PowerShell 中，请通过 `$env:NETWORKHELPER_SECRET` 设置 `NETWORKHELPER_SECRET`，或传入 `--secret-file`。

#### CLI 退出码

| 退出码 | 含义 |
| :--- | :--- |
| `0` | 命令执行成功。只读状态查询（如 `nhctl ip-update status`）即使包含历史 `lastError` 记录也返回 `0`。 |
| `1` | 操作、API 或连接失败——包括 `nhctl ip-update run` 本次尝试失败（返回非空 `lastError`）、任务忙碌冲突（`409`）、Core 连接错误或自检/健康检查异常。结构化输出（如 `--json`）仍会输出到 `stdout`，错误说明会输出到 `stderr`。 |
| `2` | 无效参数、多余位置参数或本地配置/密钥输入错误。 |

### 规则编辑与设置迁移

- 运行 `nhctl rules list --json` 查看规则 `version`。例如版本仍为 42 时，`nhctl rules patch github --expected-version 42 --tls-check inherit` 会清除 TLS 覆盖。在 TUI 规则菜单输入 `tls` 后再输入 `1 inherit`，可将第 1 条规则改回继承。也可显式指定 `true` 或 `false`。
- 在 WebUI 中，每个 `re:` 正则单独占一行。CLI 和 TUI 支持逗号分隔的模式列表，会保留 `{1,3}` 等 RE2 量词。需要字面逗号时可用 `\,`。
- WebUI 按浏览器、挂载路径和 Core 数据目录隔离预设。全选组保存组名，部分选中则保存规则 ID，均区分大小写。应用预设会按版本一次性替换启用集合。部分失效时先确认，全部失效时不改动规则。
- WebUI 与 Desktop 可互导版本 1 的 JSON 备份。确认数量后，按顺序恢复支持的 Core 设置、自有规则和订阅。备份中如包含预设列表，会替换本地预设。凭据和本地界面偏好保持原样。中途失败时已成功的步骤仍然生效。
- 请使用支持 `POST /api/v1/rules/restore` 的配套 Core。备份文件上限为 5 MiB。自定义规则按版本整批保存，冲突时停止恢复，之前成功写入的设置仍然生效。
- 还原映射会移除托管的 hosts 条目及动态映射。代理、DNS 和调度均单独控制。关闭常驻后，退出时只停止本会话启动的本地 Core。凭据、挂载路径和 TLS 模式不变时，同进程重启 WebUI 会保留浏览器会话。

### 内置 WebUI

在默认本地回环地址（`127.0.0.1:35567`，默认启用自动生成的临时 Bearer 会话令牌认证）启动内置 WebUI：

```bash
./nhctl webui
```

在回环地址使用自定义静态令牌，或配合 TLS 绑定至局域网（`--allow-lan` 必须同时启用 `--webui-auth`）：

```bash
# 本地回环 + 自定义静态 Bearer 令牌（如需在回环关闭认证可显式传入 --webui-auth=false）
./nhctl --webui-listen 127.0.0.1:35567 --webui-token-file /path/to/webui.token webui

# 局域网访问 + Bearer 令牌鉴权 + HTTPS TLS
./nhctl --webui-listen 0.0.0.0:35567 --allow-lan --webui-auth \
  --webui-token-file /path/to/webui.token \
  --webui-tls-cert /path/to/cert.pem \
  --webui-tls-key /path/to/key.pem \
  webui
```

对于远程 Linux/macOS 服务器，建议保持 WebUI 仅绑定在本地回环，并通过 SSH 端口转发进行访问：

```bash
ssh -L 35567:127.0.0.1:35567 user@remote-host
```

## 从源码构建

### 环境要求

- **Go 1.27+**（`CGO_ENABLED=0`）
- **Node.js 22+**（可选，用于 WebUI JavaScript 语法检查、4 语言 i18n 键一致性校验与契约测试）

### Linux / macOS

```bash
make build
make vet
make test
make dist
```

### Windows（PowerShell）

```powershell
.\build.ps1 -Target build
.\build.ps1 -Target vet
.\build.ps1 -Target test
.\build.ps1 -Target dist
```

### WebUI 静态 JS 契约测试

```bash
node --test internal/webui/webui_static_test.mjs
```

## 文档与许可证

- [架构设计](ARCHITECTURE.md)
- [安全策略](SECURITY.md)
- 本项目采用 **MIT + NO CLAUDE License**（`MITNC-1.0` / `LicenseRef-MITNC-1.0`）许可协议 — 详见 [LICENSE](../../../LICENSE)。
