# セキュリティポリシー

[English](../../../SECURITY.md) | [简体中文](../zh-CN/SECURITY.md) | [繁體中文](../zh-TW/SECURITY.md) | **日本語**

## サポート対象バージョン

| バージョン | サポート状況 |
| :--- | :---: |
| `1.4.x` | サポート対象 |

## 脆弱性の報告

セキュリティ上の脆弱性を発見した場合は、公開 Issue を作成せず、本リポジトリの GitHub Security Advisories から非公開で報告してください。再現手順、影響を受ける OS／バージョン、および想定される影響を含めていただけますと幸いです。報告を受領してから 48 時間以内の初回応答を目指し、検証完了後に速やかに修正を公開します。

## セキュリティアーキテクチャと保証

- **WebUI のバインドと認証**：
  - デフォルトでは、内蔵 WebUI は厳格にループバック（`127.0.0.1:35567`）にのみバインドし、Bearer トークン認証を要求します（192 ビットの一時セッショントークンを自動生成し、起動 URL フラグメント `#token=...` 経由で渡します）。ループバック上で認証を無効化すること（`--webui-auth=false` または `requireAuth: false`）は明示的なオプトアウトであり、Core プロキシ時に起動警告が出力され、未認証状態での設定変更が制限されます。
  - リッスンアドレス、非ループバック LAN バインド（`allowLan`：`requireAuth` の併用が必須）、Bearer トークン認証（`requireAuth`：16 文字以上の印字可能 ASCII 静的トークンまたは一時セッショントークン）、および HTTPS TLS 証明書は、`webui.json`、CLI フラグ、TUI、または WebUI の設定ページから構成できます。
  - `nhctl webui` / `nhctl tui` の起動時に `webui.json` が不正または未知のフィールドを含む場合は、セキュリティ設定が暗黙にダウングレードされないようフェイルクローズ（終了コード `2`）します。
  - 認証が有効な場合、ブラウザーの SSE 接続は長期シークレットをクエリ文字列に渡す代わりに、`POST /webui/sse-ticket` 経由で Bearer トークンを短命の使い捨てチケット（`30s`）へ交換します。
- **常時有効なブラウザーおよびクロスオリジン防御**：
  - レスポンスには厳格な `Content-Security-Policy`（`script-src 'self'`、`frame-ancestors 'none'`、`form-action 'self'`）、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、および `Referrer-Policy: no-referrer` を設定します。
  - `allowLan` が false の場合、DNS リバインディング対策の `Host` 検証により、非ループバックの `Host` ヘッダーはすべて拒否されます。
  - すべての `/api/v1/*` および `/webui/*` エンドポイントにおいて、スキーム＋ホストの完全一致による `Origin` 検証、すべての HTTP メソッド（`GET`/`HEAD` を含む）に対する `Sec-Fetch-Site` 検証、パストラバーサルの拒否、`Cache-Control: no-store`、および状態変更リクエストに対する `X-NH-Control: 1` ヘッダー検証を強制します。
- **シークレットと IPC の取り扱い**：
  - 制御用シークレットは生の CLI 引数（`argv`）では一切受け付けません。`--secret-file` / `--webui-token-file`（シンボリックリンクでない単一行の通常ファイル）または環境変数 `NETWORKHELPER_SECRET` / `NETWORKHELPER_WEBUI_TOKEN` を使用してください。
  - `core-endpoint.json` から検出された `NetworkHelper-Core` シークレットは WebUI プロキシによってサーバー側で注入され、ブラウザーに露出することはありません。
  - ローカル IPC エンドポイントが設定または検出された場合、API クライアントは OS 認証済みのローカル IPC（`SO_PEERCRED` / `LOCAL_PEERCRED` ピア UID 検証付き Unix ドメインソケット、または `SECURITY_ANONYMOUS` とサーバー所有者 SID 検証付き Windows 名前付きパイプ）を権威的に使用し、TCP へ暗黙にダウングレードしません。
- **OS サービスおよびセルフアップデートの強化**：
  - `InstallService` は実行バイナリとすべての親ディレクトリの所有権および ACL／権限を検証し（Windows では `SYSTEM`/`Administrators`/`TrustedInstaller`、リパースポイントでないこと、および DACL／オブジェクト ACE を検証；Unix では `uid == 0` かつ `0o022` の書き込み権限がないことを検証）、環境変数の `PATH` への依存を拒否します。また、Windows タスク XML は `SY`/`BA` のみアクセス可能な保護ディレクトリ内に書き込み、すべてのサービス記述子を検証・エスケープします。
  - `nhctl update` は許可リストに登録された GitHub リリースホストへの HTTPS 通信を強制し、実行ファイルの置き換え前に `SHA256SUMS.txt` に対するフェイルクローズ方式の SHA-256 検証を行います。
- 信頼できないネットワーク越しのリモート管理では、SSH ポートフォワーディング（`ssh -L 35567:127.0.0.1:35567 user@host`）を優先するか、`--webui-auth` と TLS（`--webui-tls-cert` / `--webui-tls-key`）の両方を有効にしてください。
