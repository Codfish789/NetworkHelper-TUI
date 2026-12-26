# NetworkHelper-TUI 架構設計

[English](../../../ARCHITECTURE.md) | [简体中文](../zh-CN/ARCHITECTURE.md) | **繁體中文** | [日本語](../ja-JP/ARCHITECTURE.md)

`NetworkHelper-TUI`（`nhctl`）將終端機／Web 呈現層、Core 生命週期管理與自動更新機制，與 `NetworkHelper-Core` 的資料平面嚴格分離。

## 套件結構

```text
cmd/nhctl                     CLI 與互動式 TUI 進入點（支援子命令前／後全域旗標、人類可讀與 --json 輸出、4 種 Shell 補全）
   ├─ internal/tui            互動式選單控制器（規則、代理／SNI、本機 DNS 轉發器、即時網域流量、告警、WebUI 服務）
   ├─ internal/webui          內嵌 5 頁 SPA WebUI + Control API v1 反向代理（預設迴環 + RequireAuth: true、自簽 TLS 產生器、驗證後 POST /webui/restart）
   ├─ internal/coremgr        Core 處理程序啟動器與 Core／WebUI 跨平台作業系統服務管理員（systemd / launchd / Windows 工作排程器 XML）
   ├─ internal/client         獨立的 Control API v1 通訊用戶端與自動重新探索提供者（Unix Socket / 具名管道 / HTTP+SSE；代理統計、歷史、Firefox 原則、告警）
   ├─ internal/updater        失敗關閉式 GitHub Releases 檢查器與經 SHA-256 驗證的原子性執行檔自動更新器
   ├─ internal/safefs         不跟隨符號連結的一般檔案讀取器與受限檔案系統輔助工具
   ├─ internal/termutil       終端機 ANSI/VT 跳脫序列清理與格式化輔助工具
   ├─ internal/i18n           內嵌 4 語系訊息目錄（en-US、zh-CN、zh-TW、ja-JP）
   └─ internal/buildinfo      建置版本（1.10.x）、提交雜湊、建置日期及 Control API 通訊協定相容性中繼資料
```

## 運作原理與解耦保證

- **零 Core 程式碼耦合與單機資料平面**：`NetworkHelper-TUI` 從不匯入 `NetworkHelper-Core` 的 Go 套件，也絕不直接修改 `/etc/hosts`、操作 DNS Socket、監聽本機 MITM／passthrough／正向代理連接埠或接觸根憑證 CA 私鑰。所有運作狀態皆專屬於 `NetworkHelper-Core` 內部，Core 資料平面嚴格限制為本機迴環。
- **優先採用作業系統驗證之本機 IPC**：`internal/client` 會從 `core-endpoint.json` 探索作用中的 Core 執行個體，並優先使用經作業系統驗證的本機傳輸通道（Linux/macOS 上具備 `SO_PEERCRED` / `LOCAL_PEERCRED` 驗證的 Unix Domain Socket；Windows 上具備 `SECURITY_ANONYMOUS` 與伺服器擁有者 SID 驗證的 Windows 具名管道），僅在不可用時才退回本機迴環 HTTP+SSE。
- **伺服器端憑證隔離與 WebUI 安全模型**：提供內嵌 WebUI 服務時（預設 `127.0.0.1:35567` + 臨時 Bearer 權杖），`internal/webui` 於伺服器端為代理請求注入 Core 金鑰；遠端管理須啟用 `allowLan` + `requireAuth` + 選用 `trustProxy` + HTTPS TLS（含 `nhctl webui tls-init`），且 `POST /webui/restart` / `POST /webui/update/apply` 均須通過驗證。
- **經驗證的自動更新**：`internal/updater` 嚴格透過 HTTPS 從白名單允許的 GitHub 主機擷取版本中繼資料與 `SHA256SUMS.txt`，在進行原子性替換前驗證執行檔的 SHA-256 摘要，並拒絕不受信任的重新導向或缺少的雜湊校驗和。
