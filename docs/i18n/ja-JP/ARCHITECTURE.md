# NetworkHelper-TUI アーキテクチャ

[English](../../../ARCHITECTURE.md) | [简体中文](../zh-CN/ARCHITECTURE.md) | [繁體中文](../zh-TW/ARCHITECTURE.md) | **日本語**

`NetworkHelper-TUI`（`nhctl`）は、ターミナル／Web のプレゼンテーション層、Core のライフサイクル管理、およびセルフアップデート機能を、`NetworkHelper-Core` のデータプレーンから厳格に分離しています。

## パッケージ構成

```text
cmd/nhctl                     CLI および対話型 TUI エントリポイント（サブコマンド前後グローバルフラグ、--json 自動化）
   ├─ internal/tui            対話型メニューコントローラー（中断可能な行リーダー、リアルタイムジョブ進捗）
   ├─ internal/webui          埋め込み SPA WebUI サーバー＋Control API v1 リバースプロキシ（既定ループバック・RequireAuth: true トークン認証、認証/LAN/TLS/リバースプロキシ対応）
   ├─ internal/coremgr        Core プロセスランチャーおよびクロスプラットフォーム OS サービスマネージャー（systemd / launchd / Windows タスクスケジューラ XML）
   ├─ internal/client         独立型 Control API v1 ワイヤクライアントおよび再検出プロバイダー（Unix ソケット / 名前付きパイプ / HTTP+SSE）
   ├─ internal/updater        フェイルクローズ方式の GitHub Releases チェッカーおよび SHA-256 検証付きアトミックバイナリセルフアップデーター
   ├─ internal/safefs         シンボリックリンク非追従の通常ファイルリーダーおよび境界付きファイルシステムヘルパー
   ├─ internal/termutil       ターミナル ANSI/VT エスケープシーケンスのサニタイズおよび整形ヘルパー
   ├─ internal/i18n           埋め込み 4 ロケールメッセージカタログ（en-US、zh-CN、zh-TW、ja-JP）
   └─ internal/buildinfo      ビルドバージョン、コミット、日時、および Control API プロトコル互換性メタデータ
```

## 動作原理と分離保証

- **Core コードとのゼロ結合**：`NetworkHelper-TUI` は `NetworkHelper-Core` の Go パッケージを一切インポートせず、`/etc/hosts`、DNS ソケット、ローカル MITM プロキシリスナー、またはルート CA 秘密鍵を直接操作しません。すべての動作状態は `NetworkHelper-Core` 内部に排他的に保持されます。
- **OS 認証済みローカル IPC の優先利用**：`internal/client` は `core-endpoint.json` から稼働中の Core インスタンスを検出し、ループバック HTTP+SSE へフォールバックする前に、OS 認証済みのローカルトランスポート（Linux/macOS では `SO_PEERCRED` / `LOCAL_PEERCRED` 検証付き Unix ドメインソケット、Windows では `SECURITY_ANONYMOUS` およびサーバー所有者 SID 検証付き Windows 名前付きパイプ）を優先して使用します。
- **サーバー側での資格情報分離**：内蔵 WebUI を提供する際、`internal/webui` はプロキシするリクエストに対してサーバー側で Core Control API シークレットを注入するため、Core の資格情報がブラウザーに露出することはありません。
- **検証済みセルフアップデート**：`internal/updater` は許可リストに登録された GitHub ホストから HTTPS 経由のみでリリースメタデータと `SHA256SUMS.txt` を取得し、アトミックな置き換えを行う前にバイナリの SHA-256 ダイジェストを検証し、信頼できないリダイレクトやチェックサム欠落を拒否します。
