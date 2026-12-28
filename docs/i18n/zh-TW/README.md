# NetworkHelper-TUI (`nhctl`)

[English](../../../README.md) | [简体中文](../zh-CN/README.md) | **繁體中文** | [日本語](../ja-JP/README.md)

## 概覽

`NetworkHelper-TUI`（`nhctl`）是面向 `NetworkHelper-Core` 的跨平台命令列工具（CLI）、互動式終端機介面（TUI）、內建 WebUI，以及 Core 背景服務／作業系統服務控制器。它可編譯為單一零 CGO 靜態執行檔（`CGO_ENABLED=0`），支援 Linux、macOS 與 Windows。

## 運作原理

- **嚴格的控制平面解耦與單機資料平面**：`nhctl` 不包含任何內嵌的 DNS、hosts、代理或 CA 實作，也從不匯入 `NetworkHelper-Core` 的 Go 套件。所有運作狀態與特權網路操作均保留於 `NetworkHelper-Core` 中，嚴格透過 **Control API v1** 存取（Linux/macOS 優先 Unix Domain Socket + `SO_PEERCRED`/`LOCAL_PEERCRED`，Windows 優先具名管道 + 擁有者 SID 驗證，回退本機迴環 HTTP+SSE）。Core 資料平面監聽（`proxyListen`、`proxyHttpListen`、`forwardListen` HTTP CONNECT/SOCKS5、`extraPorts`、`loopbackIP`、`dnsServer.listen`）嚴格限制為單機本機迴環，支援 `passthrough`（零 MITM ClientHello 分片）、`fragment`、`auto`、`random`、`empty` 與 `real` SNI 模式。
- **內建 WebUI 反向代理**：提供內嵌 5 頁單頁式控制台（`首頁`、`規則`、`代理`、`活動與診斷`、`設定`），將 Control API v1 請求反向代理至 Core 並將憑證保留於伺服器端。
  - 預設僅繫結 `127.0.0.1:35567` 並啟用 Bearer 權杖驗證（`requireAuth: true`，自動產生 192 位元臨時權杖經 `#token=...` 傳遞；僅在顯式傳入 `--webui-auth=false` 時關閉）。
  - 支援 `--webui-listen`、`--allow-lan`（須搭配 `--webui-auth`）、`--webui-trust-proxy`、子路徑反代（`--webui-base-path` / `basePath` / `X-Forwarded-Prefix`）、`HttpOnly; SameSite=Strict` Cookie 登入工作階段（`POST /webui/login` / `logout`）、HTTPS TLS（`nhctl webui tls-init`）、持久化設定（`nhctl webui config`）、作業系統服務與驗證後重啟（`POST /webui/restart`）。
  - 始終強制執行嚴格的 `Content-Security-Policy`（`script-src 'self'`）、`Host` 標頭 DNS 重新繫結檢查、精確主機 `Origin` 驗證、`Sec-Fetch-Site` Fetch Metadata 檢查，以及針對變更型請求的 `X-NH-Control: 1` 標頭驗證。
- **Core 生命週期管理與經驗證的自動更新**：透過 `core-endpoint.json` 探索執行中的 `NetworkHelper-Core` 執行個體，啟動／停止背景 Core 常駐程式，管理作業系統服務（`systemd`、`launchd` 及以 `SYSTEM` 身分執行的 Windows 工作排程器）並執行強化的執行檔／目錄擁有權與 ACL 檢查，同時支援針對白名單 GitHub Release 主機的失敗關閉式（fail-closed）SHA-256（`SHA256SUMS.txt`）HTTPS 自動更新驗證（`nhctl update`）。

## 使用方式

### 互動式 TUI

啟動選單導向的終端機介面（無須原始 TTY 模式，可在 SSH、`tmux`、精簡終端機及 Windows Terminal 中順暢運作）：

```bash
./nhctl
# 或明確指定子命令：
./nhctl tui
```

內建支援 4 種語言環境（`en-US`、`zh-CN`、`zh-TW`、`ja-JP`，以及 `auto` 自動偵測），可透過 `--lang` 選項或在 TUI 內按 `g` 即時切換。

### CLI 命令與自動化（`--json`）

所有操作命令均支援 `--json` 輸出以便於腳本自動化，且全域旗標可置於子命令之前或之後。控制金鑰絕不透過原始命令列引數傳遞；請透過 `--secret-file <path>` 或環境變數 `NETWORKHELPER_SECRET` 提供。

| 分類 | 命令 |
| :--- | :--- |
| **狀態、模式與設定** | `status`, `mode`, `config`, `version` |
| **最佳化與 Hosts** | `test`, `preview`, `apply`, `hosts`, `restore`, `backups`, `state` |
| **規則與訂閱** | `rules`（`list`/`toggle`/`group`/`add`/`patch`/`rm`/`reset`/`import`/`export`）, `sub`（`list`/`add`/`edit`/`toggle`/`preview`/`rm`/`sync`/`sync-all`） |
| **代理、CA 與 CDN 節點池** | `proxy`（`status`/`start`/`stop`/`restart`/`sni-mode`/`upstreams`/`sni-cache`/`stats`）, `redirect`, `ca`（`status`/`install`/`remove`/`rotate`/`bundle`/`firefox`/`git`/`devtools`）, `cf`（8 家內建 CDN + 自訂） |
| **自動化與告警** | `scheduler`, `ip-update`, `speed-test`, `alerts`（`status`/`set`/`test`） |
| **診斷與遙測** | `diagnose`, `history`, `dns`（`resolve`/`cache`/`server`/`system`）, `net`（`interfaces`）, `resolvers`, `health`, `doctor`, `logs`, `jobs`, `metrics`, `support-bundle`, `audit` |
| **執行期、WebUI 與更新** | `core`, `service`, `webui`（`service`/`config`/`tls-init`）, `update`, `completion` |

常用範例：

```bash
# 指定語言環境與金鑰檔案，以 JSON 格式檢視 Core 狀態
./nhctl --lang en-US --secret-file /path/to/secret status --json

# 切換運作模式並執行測速探測／套用 hosts 最佳化
./nhctl mode --hosts-optimize=true --sni-guard=true
./nhctl test --fresh
./nhctl apply --speed

# 管理系統 hosts、規則、訂閱、代理、CA 與 CDN 節點池
./nhctl hosts status
./nhctl hosts add 104.16.0.1 example.com
./nhctl backups list
./nhctl restore
./nhctl rules list
./nhctl sub sync-all --apply
./nhctl proxy status
./nhctl redirect status
./nhctl ca status
./nhctl cf custom --provider bunny set 185.152.64.1

# 控制排程、測速、診斷檢查與即時日誌
./nhctl scheduler status
./nhctl ip-update status
./nhctl speed-test status
./nhctl health
./nhctl doctor
./nhctl resolvers bench
./nhctl logs --min-level warn -f
./nhctl support-bundle > bundle.json
./nhctl audit --limit 50

# 管理 Core 背景服務、作業系統服務與經 SHA-256 驗證的自動更新
./nhctl core start
./nhctl service status
./nhctl update check
./nhctl update apply --yes
```

在 Windows PowerShell 中，請透過 `$env:NETWORKHELPER_SECRET` 設定 `NETWORKHELPER_SECRET`，或傳入 `--secret-file`。

#### CLI 結束代碼

| 結束代碼 | 意義 |
| :--- | :--- |
| `0` | 命令執行成功。唯讀狀態查詢（例如 `nhctl ip-update status`）即使記錄了歷史 `lastError` 仍會回傳 `0`。 |
| `1` | 操作、API 或連線失敗——包括 `nhctl ip-update run` 本次嘗試失敗（回傳非空 `lastError`）、工作忙碌衝突（`409`）、Core 連線錯誤或診斷／健康檢查失敗。結構化輸出（例如 `--json`）仍會寫入 `stdout`，錯誤說明則會輸出至 `stderr`。 |
| `2` | 無效旗標、未預期引數，或本機設定／金鑰輸入錯誤。 |

### 編輯規則與移轉設定

- 執行 `nhctl rules list --json` 查看規則的 `version`。若版本仍為 42，`nhctl rules patch github --expected-version 42 --tls-check inherit` 會清除 TLS 覆寫。在 TUI 規則選單先輸入 `tls`，再輸入 `1 inherit` 即可讓第 1 條規則恢復繼承。也可明確指定 `true` 或 `false`。
- 在 WebUI 中，每個 `re:` 正則請獨佔一行。CLI 和 TUI 支援以逗號分隔多個模式，並保留 `{1,3}` 等 RE2 量詞。字面上的逗號請使用 `\,`。
- WebUI 以瀏覽器、掛載路徑和 Core 資料目錄區隔預設。完整選取的群組儲存群組名稱，部分選取則儲存規則 ID，兩者皆區分大小寫。套用預設會檢查版本並一次取代啟用清單。部分失效時先確認，全部失效時不變更規則。
- WebUI 和 Desktop 可互相匯入版本 1 的 JSON 備份。確認數量後依序還原支援的 Core 設定、自訂規則和訂閱。備份若包含預設清單，會取代本機預設。認證資料與本機介面偏好維持原狀。中途失敗時先前成功的步驟仍然生效。
- 請搭配支援 `POST /api/v1/rules/restore` 的 Core。備份檔案上限為 5 MiB。自訂規則依版本整批儲存，發生衝突時停止還原，先前成功寫入的設定仍然生效。
- 還原對應會移除受管理的 hosts 項目與動態對應。代理、DNS 和排程均各自控制。關閉持久化後，結束時只會停止此工作階段啟動的本機 Core。認證資料、掛載路徑與 TLS 模式不變時，在同一程序內重新啟動 WebUI 會保留瀏覽器工作階段。

### 內建 WebUI

在預設本機迴環位址（`127.0.0.1:35567`，預設啟用自動產生的臨時 Bearer 工作階段權杖驗證）啟動內建 WebUI：

```bash
./nhctl webui
```

在迴環位址使用自訂靜態權杖，或搭配 TLS 繫結至區域網路（`--allow-lan` 必須同時啟用 `--webui-auth`）：

```bash
# 本機迴環 + 自訂靜態 Bearer 權杖（如需在迴環停用驗證可明確傳入 --webui-auth=false）
./nhctl --webui-listen 127.0.0.1:35567 --webui-token-file /path/to/webui.token webui

# 區域網路存取 + Bearer 權杖驗證 + HTTPS TLS
./nhctl --webui-listen 0.0.0.0:35567 --allow-lan --webui-auth \
  --webui-token-file /path/to/webui.token \
  --webui-tls-cert /path/to/cert.pem \
  --webui-tls-key /path/to/key.pem \
  webui
```

針對遠端 Linux/macOS 伺服器，建議維持 WebUI 僅繫結於本機迴環，並透過 SSH 通道連線：

```bash
ssh -L 35567:127.0.0.1:35567 user@remote-host
```

## 從原始碼建置

### 前置需求

- **Go 1.27+**（`CGO_ENABLED=0`）
- **Node.js 22+**（選用，用於 WebUI JavaScript 語法檢查、4 語系 i18n 鍵值一致性驗證與契約測試）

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

### WebUI 靜態 JS 契約測試

```bash
node --test internal/webui/webui_static_test.mjs
```

## 文件與授權條款

- [架構設計](ARCHITECTURE.md)
- [安全性政策](SECURITY.md)
- 本專案採用 **MIT + NO CLAUDE License**（`MITNC-1.0` / `LicenseRef-MITNC-1.0`）授權 — 詳見 [LICENSE](../../../LICENSE)。
