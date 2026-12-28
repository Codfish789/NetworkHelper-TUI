# NetworkHelper-TUI (`nhctl`)

[English](../../../README.md) | [简体中文](../zh-CN/README.md) | [繁體中文](../zh-TW/README.md) | **日本語**

## 概要

`NetworkHelper-TUI`（`nhctl`）は、`NetworkHelper-Core` 向けのクロスプラットフォーム CLI、対話型 TUI、内蔵 WebUI、および Core デーモン／OS サービスコントローラーです。Linux、macOS、Windows 向けに単一のゼロ CGO 静的バイナリ（`CGO_ENABLED=0`）としてビルドできます。

## 動作原理

- **厳格なコントロールプレーン分離と単一マシン・データプレーン**：`nhctl` は DNS、hosts、プロキシ、CA の実装を一切内蔵せず、`NetworkHelper-Core` の Go パッケージもインポートしません。すべての状態と特権ネットワーク操作は `NetworkHelper-Core` 側に集約され、**Control API v1** のみを介してアクセスします（Unix ドメインソケット / Windows 名前付きパイプ優先、ループバック HTTP+SSE フォールバック）。Core のデータプレーンリスナー（`proxyListen`、`proxyHttpListen`、`forwardListen` HTTP CONNECT/SOCKS5、`extraPorts`、`loopbackIP`、`dnsServer.listen`）は厳格にループバック限定で、`passthrough`（ゼロ MITM ClientHello フラグメント）・`fragment`・`auto`・`random`・`empty`・`real` の各 SNI モードに対応します。
- **内蔵 WebUI リバースプロキシ**：5 ページ構成の埋め込み SPA ダッシュボードを提供し、Core 資格情報をサーバー側に保持したまま Control API v1 リクエストを中継します。
  - デフォルトでは `127.0.0.1:35567` にのみバインドし、Bearer トークン認証を有効化します（`requireAuth: true`、192 ビット一時トークンを `#token=...` 経由で引き渡し；ループバック上で無効化するには明示的に `--webui-auth=false` を指定）。
  - `--webui-listen`、`--allow-lan`（`--webui-auth` 併用必須）、`--webui-trust-proxy`、サブパス配置（`--webui-base-path` / `basePath` / `X-Forwarded-Prefix`）、`HttpOnly; SameSite=Strict` Cookie セッション認証（`POST /webui/login` / `logout`）、HTTPS TLS（`nhctl webui tls-init`）、永続設定（`nhctl webui config`）、OS サービス管理、認証済み再起動（`POST /webui/restart`）に対応しています。
  - 厳格な `Content-Security-Policy`（`script-src 'self'`）、`Host` ヘッダーによる DNS リバインディング検証、厳密なホスト一致による `Origin` 検証、`Sec-Fetch-Site` Fetch Metadata 検証、および状態変更リクエストに対する `X-NH-Control: 1` ヘッダー検証を常時強制します。
- **Core ライフサイクル管理と検証済みセルフアップデート**：`core-endpoint.json` を通じて稼働中の `NetworkHelper-Core` インスタンスを検出し、バックグラウンド Core デーモンの起動・停止や OS サービス（`systemd`、`launchd`、`SYSTEM` 権限で動作する Windows タスクスケジューラ）を強化されたバイナリ／ディレクトリ所有権および ACL チェック付きで管理します。さらに、許可リストに登録された GitHub リリースホストに対して、フェイルクローズ方式の SHA-256（`SHA256SUMS.txt`）検証付き HTTPS セルフアップデート（`nhctl update`）を実行します。

## 使い方

### 対話型 TUI

メニュー駆動のターミナル UI を起動します（raw TTY モード不要のため、SSH、`tmux`、最小構成のターミナル、Windows Terminal でそのまま動作します）：

```bash
./nhctl
# または明示的に指定：
./nhctl tui
```

4 つの埋め込みロケール（`en-US`、`zh-CN`、`zh-TW`、`ja-JP`、および `auto` 自動検出）に対応しており、`--lang` フラグまたは TUI 内の `g` キーで切り替えられます。

### CLI コマンドと自動化（`--json`）

すべての操作コマンドはスクリプト自動化向けの `--json` 出力に対応しており、グローバルフラグはサブコマンドの前後どちらにも指定できます。制御用シークレットは生の CLI 引数では受け付けません。`--secret-file <path>` または環境変数 `NETWORKHELPER_SECRET` を使用してください。

| グループ | コマンド |
| :--- | :--- |
| **ステータス・モード・設定** | `status`, `mode`, `config`, `version` |
| **最適化と Hosts** | `test`, `preview`, `apply`, `hosts`, `restore`, `backups`, `state` |
| **ルールと購読** | `rules`（`list`/`toggle`/`group`/`add`/`patch`/`rm`/`reset`/`import`/`export`）, `sub`（`list`/`add`/`edit`/`toggle`/`preview`/`rm`/`sync`/`sync-all`） |
| **プロキシ・CA・CDN プール** | `proxy`（`status`/`start`/`stop`/`restart`/`sni-mode`/`upstreams`/`sni-cache`/`stats`）, `redirect`, `ca`（`status`/`install`/`remove`/`rotate`/`bundle`/`firefox`/`git`/`devtools`）, `cf`（8 社の組み込み CDN＋カスタム） |
| **自動化とアラート** | `scheduler`, `ip-update`, `speed-test`, `alerts`（`status`/`set`/`test`） |
| **診断とテレメトリ** | `diagnose`, `history`, `dns`（`resolve`/`cache`/`server`/`system`）, `net`（`interfaces`）, `resolvers`, `health`, `doctor`, `logs`, `jobs`, `metrics`, `support-bundle`, `audit` |
| **ランタイム・WebUI・更新** | `core`, `service`, `webui`（`service`/`config`/`tls-init`）, `update`, `completion` |

主な実行例：

```bash
# ロケールとシークレットファイルを指定して Core ステータスを JSON で確認
./nhctl --lang en-US --secret-file /path/to/secret status --json

# 動作モードの切り替えと hosts 最適化の測定・適用
./nhctl mode --hosts-optimize=true --sni-guard=true
./nhctl test --fresh
./nhctl apply --speed

# システム hosts、ルール、購読、プロキシ、CA、CDN プールの管理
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

# スケジュール、速度測定、診断、リアルタイムログの確認・制御
./nhctl scheduler status
./nhctl ip-update status
./nhctl speed-test status
./nhctl health
./nhctl doctor
./nhctl resolvers bench
./nhctl logs --min-level warn -f
./nhctl support-bundle > bundle.json
./nhctl audit --limit 50

# Core デーモン、OS サービス、SHA-256 検証済みセルフアップデートの管理
./nhctl core start
./nhctl service status
./nhctl update check
./nhctl update apply --yes
```

Windows PowerShell では、`$env:NETWORKHELPER_SECRET` で環境変数 `NETWORKHELPER_SECRET` を設定するか、`--secret-file` を指定してください。

#### CLI 終了コード

| 終了コード | 意味 |
| :--- | :--- |
| `0` | コマンド成功。読み取り専用のステータス照会（`nhctl ip-update status` など）は、過去の `lastError` が記録されていても `0` で終了します。 |
| `1` | 操作・API・接続エラー（`nhctl ip-update run` の実行失敗による非空の `lastError`、ジョブ実行中の競合 `409`、Core 接続失敗、診断・ヘルスチェック異常など）。`--json` などの構造化出力はそのまま `stdout` に出力され、エラー詳細は `stderr` に書き出されます。 |
| `2` | 不正なフラグ、想定外の引数、またはローカル設定・シークレット入力のエラー。 |

### ルールの編集と設定の移行

- `nhctl rules list --json` でルールの `version` を確認します。バージョンが 42 のままなら `nhctl rules patch github --expected-version 42 --tls-check inherit` で TLS の上書きを解除できます。TUI のルールメニューでは `tls` に続けて `1 inherit` を入力すると、1 番のルールが継承に戻ります。`true` と `false` も指定できます。
- WebUI では `re:` の正規表現を 1 行に 1 件ずつ入力します。CLI と TUI はカンマ区切りに対応し、`{1,3}` などの RE2 の量指定子を保持します。通常のカンマを含めるには `\,` を使います。
- WebUI のプリセットはブラウザー、マウントパス、Core のデータディレクトリごとに保存されます。全選択したグループは名前で、一部だけ選択した場合はルール ID で記録し、大文字と小文字を区別します。適用時にバージョンを確認して有効なルールを一括で置き換えます。一部のみ一致する場合は確認を求め、一致がなければ何も変更しません。
- WebUI と Desktop はバージョン 1 の JSON バックアップを交換できます。件数の確認後、対応する Core 設定、カスタムルール、購読の順に復元します。プリセット一覧が含まれる場合はローカルの一覧を置き換えます。認証情報とローカルの UI 設定は維持されます。途中で失敗した場合も、成功した変更は残ります。
- `POST /api/v1/rules/restore` に対応する Core を使用してください。バックアップは 5 MiB までです。カスタムルールをバージョン付きで一括保存し、競合時には復元を中止します。先に保存した設定は維持されます。
- マッピングを復元すると管理対象の hosts エントリと動的マッピングが削除されます。プロキシ、DNS、スケジューラは個別に操作します。永続化を無効にした場合、終了時に停止するのはこのセッションが起動したローカル Core のみです。認証情報、マウントパス、TLS モードが同じ場合、同一プロセス内での WebUI の再起動後もブラウザーセッションを維持します。

### 内蔵 WebUI

デフォルトのループバック（`127.0.0.1:35567`、自動生成の一時 Bearer セッショントークン認証が有効）で内蔵 WebUI を起動します：

```bash
./nhctl webui
```

ループバック上でカスタム静的トークンを使用するか、TLS 付きで LAN にバインドします（`--allow-lan` には `--webui-auth` が必須です）：

```bash
# ループバック＋カスタム静的 Bearer トークン（ループバック上で認証を無効化するには --webui-auth=false）
./nhctl --webui-listen 127.0.0.1:35567 --webui-token-file /path/to/webui.token webui

# LAN アクセス＋Bearer トークン認証＋HTTPS TLS
./nhctl --webui-listen 0.0.0.0:35567 --allow-lan --webui-auth \
  --webui-token-file /path/to/webui.token \
  --webui-tls-cert /path/to/cert.pem \
  --webui-tls-key /path/to/key.pem \
  webui
```

リモートの Linux/macOS サーバーでは、WebUI をループバックにバインドしたまま SSH トンネル経由で接続することを推奨します：

```bash
ssh -L 35567:127.0.0.1:35567 user@remote-host
```

## ソースからのビルド

### 前提条件

- **Go 1.27+**（`CGO_ENABLED=0`）
- **Node.js 22+**（任意：WebUI JavaScript の構文チェック、4 ロケール i18n キー整合性チェック、コントラクトテスト用）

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

### WebUI 静的 JS コントラクトテスト

```bash
node --test internal/webui/webui_static_test.mjs
```

## ドキュメントとライセンス

- [アーキテクチャ](ARCHITECTURE.md)
- [セキュリティポリシー](SECURITY.md)
- **MIT + NO CLAUDE License**（`MITNC-1.0` / `LicenseRef-MITNC-1.0`）のもとでライセンスされています — 詳細は [LICENSE](../../../LICENSE) を参照してください。
