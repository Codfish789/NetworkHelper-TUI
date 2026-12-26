# セキュリティポリシー

[English](../../../SECURITY.md) | [简体中文](../zh-CN/SECURITY.md) | [繁體中文](../zh-TW/SECURITY.md) | **日本語**

## サポート対象バージョン

| バージョン | サポート状況 |
| :--- | :---: |
| `1.10.x` | サポート対象 |

## 脆弱性の報告

セキュリティ上の脆弱性を発見した場合は、公開 Issue を作成せず、本リポジトリの GitHub Security Advisories から非公開で報告してください。再現手順、影響を受ける OS／バージョン、および想定される影響を含めていただけますと幸いです。報告を受領してから 48 時間以内の初回応答を目指し、検証完了後に速やかに修正を公開します。

## セキュリティアーキテクチャと保証

- **単一マシン・ループバック・データプレーン境界**：
  - Core データプレーンリスナー（`proxyListen`、`proxyHttpListen`、`forwardListen` HTTP CONNECT/SOCKS5、`extraPorts`、`loopbackIP`、`dnsServer.listen`）は `nhctl` と `NetworkHelper-Core` の双方でループバック限定に検証されます。
  - `passthrough` SNI モードでは MITM 復号を行わず TLS ClientHello 分割のみを実施するため、ローカル Root CA の信頼登録は不要です。
- **WebUI のバインド・TLS・認証**：
  - デフォルトでは `127.0.0.1:35567` に限定して Bearer トークン認証を強制します（`requireAuth: true`、192 ビット一時トークンを `#token=...` 経由で引き渡し）。ループバック上での認証無効化は明示的なオプトアウトとなり、機微な変更（`POST /webui/restart`、`POST /webui/update/apply`、LAN/TLS/トークン変更）を `403 FORBIDDEN_UNAUTH_CHANGE` で拒否します。
  - `webui.json`、`nhctl webui config`、CLI フラグ、TUI、WebUI 設定ページで `allowLan`・`trustProxy`・`requireAuth`・HTTPS TLS 証明書を構成でき、`nhctl webui tls-init` は Go 標準ライブラリのみで ECDSA P-256 自己署名証明書と `0600`/制限 DACL の秘密鍵を生成します。
  - `nhctl webui` / `nhctl tui` の起動時に `webui.json` が不正または未知のフィールドを含む場合は、セキュリティ設定が暗黙にダウングレードされないようフェイルクローズ（終了コード `2`）します。
  - 認証が有効な場合、ブラウザーの SSE 接続は長期シークレットをクエリ文字列に渡す代わりに、`POST /webui/sse-ticket` 経由で Bearer トークンを短命の使い捨てチケット（`30s`）へ交換します。
- **常時有効なブラウザーおよびクロスオリジン防御**：
  - レスポンスには厳格な `Content-Security-Policy`（`script-src 'self'`、`frame-ancestors 'none'`、`form-action 'self'`）、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、および `Referrer-Policy: no-referrer` を設定します。
  - `allowLan` が false の場合、DNS リバインディング対策の `Host` 検証により、非ループバックの `Host` ヘッダーはすべて拒否されます。
  - すべての `/api/v1/*` および `/webui/*` エンドポイントにおいて、スキーム＋ホストの完全一致による `Origin` 検証、すべての HTTP メソッド（`GET`/`HEAD` を含む）に対する `Sec-Fetch-Site` 検証、パストラバーサルの拒否、`Cache-Control: no-store`、および状態変更リクエストに対する `X-NH-Control: 1` ヘッダー検証を強制します。
- **シークレットと IPC の取り扱い**：
  - 制御用シークレットおよびアラートトークンは生の CLI 引数（`argv`）で受け付けず API JSON スナップショットにも出力しません。`--secret-file` / `--webui-token-file` / `--token-file` または環境変数 `NETWORKHELPER_SECRET` / `NETWORKHELPER_WEBUI_TOKEN` を使用してください。
  - `core-endpoint.json` から検出された `NetworkHelper-Core` シークレットは WebUI プロキシによってサーバー側で注入され、ブラウザーに露出することはありません。
  - ローカル IPC エンドポイントが設定または検出された場合、API クライアントは OS 認証済みのローカル IPC（`SO_PEERCRED` / `LOCAL_PEERCRED` ピア UID 検証付き Unix ドメインソケット、または `SECURITY_ANONYMOUS` とサーバー所有者 SID 検証付き Windows 名前付きパイプ）を権威的に使用し、TCP へ暗黙にダウングレードしません。
- **OS サービスおよびセルフアップデートの強化**：
  - `InstallService` は実行バイナリとすべての親ディレクトリの所有権および ACL／権限を検証し（Windows では `SYSTEM`/`Administrators`/`TrustedInstaller`、リパースポイントでないこと、および DACL／オブジェクト ACE を検証；Unix では `uid == 0` かつ `0o022` の書き込み権限がないことを検証）、環境変数の `PATH` への依存を拒否します。また、Windows タスク XML は `SY`/`BA` のみアクセス可能な保護ディレクトリ内に書き込み、すべてのサービス記述子を検証・エスケープします。
  - `nhctl update` は許可リストに登録された GitHub リリースホストへの HTTPS 通信を強制し、実行ファイルの置き換え前に `SHA256SUMS.txt` に対するフェイルクローズ方式の SHA-256 検証を行います。
- 信頼できないネットワーク越しのリモート管理では、SSH ポートフォワーディング（`ssh -L 35567:127.0.0.1:35567 user@host`）を優先するか、`--webui-auth` と TLS（`--webui-tls-cert` / `--webui-tls-key`）の両方を有効にしてください。
