# 安全性政策

[English](../../../SECURITY.md) | [简体中文](../zh-CN/SECURITY.md) | **繁體中文** | [日本語](../ja-JP/SECURITY.md)

## 支援的版本

| 版本 | 支援狀態 |
| :--- | :---: |
| `1.10.x` | 支援 |

## 回報安全性弱點

請透過本儲存庫的 GitHub Security Advisories 私下回報安全性弱點，切勿公開建立 Issue。回報時請附上重現步驟、受影響的作業系統／版本以及潛在影響。我們致力於在 48 小時內確認收到回報，並於驗證後儘速發布修補版本。

## 安全架構與保證

- **單機迴環資料平面邊界**：
  - Core 資料平面監聽位址（`proxyListen`、`proxyHttpListen`、`forwardListen` HTTP CONNECT/SOCKS5、`extraPorts`、`loopbackIP` 與 `dnsServer.listen`）在 `nhctl` 與 `NetworkHelper-Core` 雙端均嚴格驗證為本機迴環限定。
  - 選用 `passthrough` SNI 模式時僅執行零 MITM 的 TLS ClientHello 分片，無需信任本機 Root CA。
- **WebUI 繫結、TLS 與身分驗證**：
  - 預設情況下，內建 WebUI 嚴格繫結至本機迴環位址（`127.0.0.1:35567`）並要求 Bearer 權杖驗證（`requireAuth: true`，自動產生 192 位元臨時權杖並透過 `#token=...` 傳遞）。停用驗證屬於明確降級選項，並以 `403 FORBIDDEN_UNAUTH_CHANGE` 封鎖敏感變更（`POST /webui/restart`、`POST /webui/update/apply`、LAN/TLS/權杖變更）。
  - 可透過 `webui.json`、`nhctl webui config`、CLI 旗標、TUI 或 WebUI 設定頁面管理監聽位址、`allowLan`、`trustProxy`、`requireAuth` 與 HTTPS TLS 憑證；`nhctl webui tls-init` 僅使用 Go 標準庫產生 ECDSA P-256 自簽憑證並以 `0600`/嚴格 DACL 保護私鑰。
  - 啟動 `nhctl webui` / `nhctl tui` 時，若 `webui.json` 檔案無效或包含未知欄位，系統將以失敗關閉模式終止（結束碼 `2`），確保安全設定絕不會被靜默降級。
  - 啟用驗證後，瀏覽器的 SSE 連線會先透過 `POST /webui/sse-ticket` 以 Bearer 權杖換取短效一次性票證（`30s`），而非在查詢字串中傳遞長期有效的金鑰。
- **常時啟用的瀏覽器與跨來源防禦**：
  - 回應標頭均強制設定嚴格的 `Content-Security-Policy`（`script-src 'self'`、`frame-ancestors 'none'`、`form-action 'self'`）、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY` 及 `Referrer-Policy: no-referrer`。
  - 每當 `allowLan` 為 false 時，DNS 重新繫結 `Host` 驗證會拒絕所有非迴環的 `Host` 標頭。
  - 所有 `/api/v1/*` 與 `/webui/*` 端點均強制執行精確通訊協定 + 主機的 `Origin` 比對、涵蓋所有 HTTP 方法（包含 `GET`/`HEAD`）的 `Sec-Fetch-Site` 驗證、路徑遍歷拒絕、`Cache-Control: no-store`，以及針對變更型請求的 `X-NH-Control: 1` 標頭驗證。
- **金鑰與 IPC 處理**：
  - 控制金鑰與告警權杖絕不接受以原始 CLI 引數（`argv`）傳入或於 API JSON 快照回顯；請使用 `--secret-file` / `--webui-token-file` / `--token-file` 或環境變數 `NETWORKHELPER_SECRET` / `NETWORKHELPER_WEBUI_TOKEN`。
  - 從 `core-endpoint.json` 探索到的 `NetworkHelper-Core` 金鑰由 WebUI 代理於伺服器端注入，絕不暴露給瀏覽器。
  - 只要設定或探索到本機 IPC 端點，API 用戶端即權威使用經作業系統驗證的本機 IPC（具備 `SO_PEERCRED` / `LOCAL_PEERCRED` 對端 UID 驗證的 Unix Domain Socket，或具備 `SECURITY_ANONYMOUS` 與伺服器擁有者 SID 驗證的 Windows 具名管道），絕不靜默降級至 TCP。
- **作業系統服務與自動更新強化**：
  - `InstallService` 會驗證執行檔與所有上層祖先目錄的擁有權與 ACL／權限（Windows 檢查 `SYSTEM`/`Administrators`/`TrustedInstaller`、非重解析點及 DACL／物件 ACE；Unix 檢查 `uid == 0` 且無 `0o022` 寫入權限），拒絕依賴環境變數 `PATH`，於僅限 `SY`/`BA` 存取的受保護目錄中寫入 Windows 工作 XML，並驗證與跳脫所有服務描述子。
  - `nhctl update` 強制透過 HTTPS 連線至白名單允許的 GitHub Release 主機，並在替換執行檔前依據 `SHA256SUMS.txt` 執行失敗關閉式 SHA-256 驗證。
- 在不受信任的網路上進行遠端管理時，建議優先使用 SSH 連接埠轉送（`ssh -L 35567:127.0.0.1:35567 user@host`），或同時啟用 `--webui-auth` 與 TLS（`--webui-tls-cert` / `--webui-tls-key`）。
