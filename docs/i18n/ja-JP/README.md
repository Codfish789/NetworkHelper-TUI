# NetworkHelper-TUI (`nhctl`)

[English](../../../README.md) | [简体中文](../zh-CN/README.md) | [繁體中文](../zh-TW/README.md) | **日本語**

## 概要

`NetworkHelper-TUI`（`nhctl`）は、`NetworkHelper-Core` 向けのクロスプラットフォーム CLI、対話型 TUI、内蔵 WebUI、および Core デーモン／OS サービスコントローラーです。Linux、macOS、Windows 向けに単一のゼロ CGO 静的バイナリ（`CGO_ENABLED=0`）としてビルドできます。

## 動作原理

- **厳格なコントロールプレーン分離**：`nhctl` は DNS、hosts、プロキシ、CA の実装を一切内蔵せず、`NetworkHelper-Core` の Go パッケージもインポートしません。すべての状態と特権ネットワーク操作は `NetworkHelper-Core` 側に集約されており、**Control API v1** のみを介してアクセスします（Linux/macOS では `SO_PEERCRED` / `LOCAL_PEERCRED` によるピア UID 検証付き Unix ドメインソケット、Windows ではサーバー所有者 SID 検証付き Windows 名前付きパイプを優先使用し、利用できない場合のみループバック HTTP+SSE へフォールバックします）。
- **内蔵 WebUI リバースプロキシ**：埋め込み SPA ダッシュボードを提供し、Core 資格情報をサーバー側に保持したまま Control API v1 リクエストを Core へリバースプロキシします。
  - デフォルトでは `127.0.0.1:35567` にのみバインドし、Bearer トークン認証を有効化します（192 ビットの一時セッショントークンを自動生成し、起動 URL の `#token=...` 経由で渡します；ループバック上で無効化するには明示的に `--webui-auth=false` を指定してください）。
  - リッスンアドレスのカスタマイズ（`--webui-listen`）、任意の非ループバック LAN バインド（`--allow-lan`、`--webui-auth` の併用が必須）、Bearer トークン認証（`--webui-auth`：16 文字以上の静的トークンまたは一時セッショントークン＋短命の使い捨て SSE チケット）、および TLS（`--webui-tls-cert` / `--webui-tls-key`）に対応しています。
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
| **ステータスとモード** | `status`, `mode`, `version` |
| **最適化と Hosts** | `test`, `apply`, `hosts`, `restore`, `backups` |
| **ルールと購読** | `rules`, `sub` |
| **プロキシ・CA・CDN プール** | `proxy`, `redirect`, `ca`, `cf` |
| **自動化とスケジュール** | `scheduler`, `ip-update`, `speed-test` |
| **診断とテレメトリ** | `resolvers`, `health`, `doctor`, `logs`, `support-bundle`, `audit` |
| **ランタイム・WebUI・更新** | `core`, `service`, `webui`, `update` |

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
