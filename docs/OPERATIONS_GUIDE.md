# 構築・運用・移行ガイド（OPERATIONS_GUIDE.md）

## 1. 事前準備（Redmine 側）

Redmine プラグインの追加は不要です。読み取り試用（Phase 1）はカスタムフィールド未作成でも動作します。フル機能を使う場合のみ、標準の管理画面から以下を用意してください。

### 1.1 カスタムフィールド作成（対象：チケット、対象プロジェクト：`team_routine` / `team_knowledge`）
| 名前 | 形式 | 備考 |
| --- | --- | --- |
| `kb_type` | リスト（またはテキスト） | 選択肢：`手順書`, `業務メモ`, `困りごと`, `まとめ`（推奨） |
| `kb_emoji` | テキスト | 任意。絵文字 1 文字（未設定時はタイトルから自動判定） |
| `kb_summary_ids` | テキスト | 任意。まとめ記事の子チケット ID（例：`2001,2002,1001`） |

※「役に立った」カウント・閲覧数（PV）・お気に入りはサーバー側のローカル JSON（`data/reactions.json` / `data/views.json` / `data/user_data.json`）で管理するため、Redmine 側にリアクション用カスタムフィールドを作る必要はありません（既存チケットに `kb_reactions_json` が入っている場合は初回読み込み時に自動引き継ぎされます）。

### 1.2 ステータス確認・テキスト書式
- 公開系（`公開中` / `新規` 等）、解決済み（`解決済み`）、アーカイブ用（`アーカイブ` または既存の `却下` / `廃止`）のステータス ID を確認します。
- サイト上から「アーカイブ」および「困りごとを解決済みにする」を使うため、`config.yaml` の `archive_status_id`・`resolved_status_id` を設定してください。
- 本番 Redmine のテキスト書式が Textile の場合は、`config.yaml` の `redmine.text_formatting` を `"textile"` に設定してください（既定は `"markdown"`）。

---

## 2. ビルドと設定ファイル自動生成

### 2.1 単一 `.exe` のビルド（開発端末）
```powershell
cd C:\path\to\redmine-knowledge-hub
.\build.ps1
```
生成物：`redmine-knowledge-hub.exe`（Node.js / Go / DB 不要でサーバーへそのまま配置可能）。

### 2.2 `config.yaml` の自動生成と疎通確認
```powershell
$env:REDMINE_API_KEY = "your-redmine-api-key"
.\redmine-knowledge-hub.exe -discover-redmine `
  -redmine-url "https://redmine.example.local" `
  -projects "team_routine,team_knowledge" -out config.yaml

# 生成した config.yaml の確認・接続テスト ＆ バージョン確認
.\redmine-knowledge-hub.exe -check-config -config config.yaml
.\redmine-knowledge-hub.exe -version
```

---

## 3. Windows Server / IIS 本番配置

### 3.1 IIS リバースプロキシ（URL Rewrite + ARR + Windows 認証）
> [!IMPORTANT]
> IIS の URL Rewrite インバウンドルールは認証前（`BeginRequest`）に実行されるため、`<set name="HTTP_X_REMOTE_USER" value="{LOGON_USER}" />` では常に空文字になり `guest` 扱いになります。必ず以下の `PostAuthenticateRequest` モジュールを併用してください。

1. IIS サイトで **Windows 認証** を有効化（匿名認証は無効化）し、アプリケーションプールを **`.NET CLR バージョン v4.0`（統合パイプライン）** に設定。
2. [docs/iis/App_Code/RemoteUserHeaderModule.cs](iis/App_Code/RemoteUserHeaderModule.cs) を IIS サイトルートの `App_Code\RemoteUserHeaderModule.cs` へ配置（Visual Studio 不要・IIS が自動コンパイルし、`PostAuthenticateRequest` で認証済みユーザー名を `X-Remote-User` へ付与＋クライアント偽装ヘッダを除去します）。
3. [docs/iis-web.config.example](iis-web.config.example) をサイトルートへ `web.config` として配置し、`127.0.0.1:8080` へプロキシ転送する。
4. `config.yaml` の `server.trusted_proxies` に `["127.0.0.1", "::1"]` を設定し、IIS 経由の `X-Remote-User` のみ受理させる（サブパス公開時は `server.base_path: "/kb"` を指定可能）。
   - ※ .NET 4.x を使わずに構成したい場合は、ASP.NET Core YARP（`WindowsAuthentication` + `HttpContext.User.Identity.Name` 転送）を前段に置く代替構成も可能です。

### 3.2 Windows サービス化（NSSM / WinSW 例）
```powershell
# 例：NSSM でバックグラウンドサービス登録
nssm install RedmineKnowledgeHub "C:\Apps\redmine-knowledge-hub\redmine-knowledge-hub.exe" "-config C:\Apps\redmine-knowledge-hub\config.yaml"
nssm set RedmineKnowledgeHub AppEnvironmentExtra "REDMINE_API_KEY=your-api-key"
nssm start RedmineKnowledgeHub
```

### 3.3 ローカル永続化ファイル（`data/`）とバックアップ・ダッシュボード設定
- 既定では `config.yaml` と同じ場所の **`data/` フォルダ** 配下に自動保存されます（`server.data_dir` で変更可。Windows サービス起動時でも `System32` へ書き込まない設計）。
  - `data/views.json`（記事別 PV・月別 PV・記事別月別 PV）
  - `data/reactions.json`（記事別「役に立った」カウント・複数日履歴）
  - `data/user_data.json`（ユーザー別お気に入り）
- いずれも 400ms デバウンス原子的書き込み＋7 日分の日次 `.bak` ローテーション＋破損時の `.corrupt.*` 退避＆最新 `.bak` 自動復旧を実行します。
- **バックアップ／サーバー移行対象**：記事本体は Redmine 側にあるため、本アプリ側は **`config.yaml` と `data/` フォルダ** のみをバックアップしてください。
- `server.launch_month: "2026-12"` のように導入開始月を設定すると、ダッシュボード最下部に「導入前（Redmine 単独）vs 導入後（月平均）」の折りたたみ比較セクションが表示されます。

---

## 4. Microsoft Teams 週次ダイジェスト ＆ 月次レポート（タスクスケジューラ）

Microsoft Teams チャネルで「Workflows（Webhook 要求を受信したときにチャネルに投稿する）」を作成し、Webhook URL を取得します。

```powershell
# 1. まずはドライランで Adaptive Card JSON を確認
.\redmine-knowledge-hub.exe -config config.yaml -notify-digest-dry-run

# 2. 本番送信テスト
$env:DIGEST_WEBHOOK_URL = "https://prod-xx.japaneast.logic.azure.com/..."
.\redmine-knowledge-hub.exe -config config.yaml -notify-digest

# 3. 月次レポート出力（Markdown / CSV）
.\redmine-knowledge-hub.exe -config config.yaml -monthly-report -months 6 -format md
.\redmine-knowledge-hub.exe -config config.yaml -monthly-report -months 6 -format csv
```
Windows タスクスケジューラで毎週月曜 9:00 等に `-notify-digest` を実行するタスクを登録すると、「今週の活動サマリー（5 KPI FactSet）・新着ナレッジ・今週のレベルアップ・回答待ちの困りごと・今月よく見られた記事」が Teams へ配信されます。また、`digest.webhook_url`（または `DIGEST_WEBHOOK_URL`）が設定されていれば、記事が 100 / 500 / 1000 PV に到達した際にお祝い通知を自動送信します。

---

## 5. チーム向け GitHub Copilot Agent Skill 配布（MCP 不要）

MCP サーバーは不要です。スキルから本サイトの高速 REST API（`GET /api/index`, `GET /api/search`, `GET /api/articles/{id}`, `POST /api/articles/check-duplicates` 等）を直接呼び出します。

1. **推奨（ゼロ設定配布）**: チーム共通の Git リポジトリに `.github/skills/kb-search/SKILL.md` と `.github/skills/kb-submit/SKILL.md` をコミットして `git pull` で配布します。
2. **個人 PC への 1 クリック自動導入**: 稼働中サイト右上の **「投稿する → Copilot スキル設定」** モーダルから **「Copilot App で自動導入する」** を押すと、Copilot が `bundle.zip` の取得・展開・疎通確認まで自動実行します（手動 ZIP ダウンロードも可）。
3. **チーム固有スキルの追加配布**: 配布元 Redmine チケットの ID を `config.yaml` の `mapping.copilot_skill_issue_ids` へ登録しておくと、そのチケットに添付した ZIP ファイルが自動的にモーダルへ一覧表示・配布されます。

---

## 6. 運用チェックリスト・トラブルシューティング
- **記事が更新されたのに反映されない**: キャッシュ TTL（既定 60 秒）経過を待つか、ヘッダーの更新アイコン（`POST /api/refresh`）を押してください。
- **日本語ファイル名の添付が 404 になる**: IIS の `web.config` で `<requestFiltering allowDoubleEscaping="true" />` が設定されているか確認してください。
- **ダッシュボードの自分のバッジが全て Lv.0 のまま**: IIS ログイン名と Redmine 表示名が異なる場合、`config.yaml` の `redmine.user_login_map` で紐づけてください。
- **`ghapp://` リンクを押しても反応しない**: クライアント端末に GitHub Copilot App がインストールされているか確認してください（未導入端末でもサイト内の検索・困りごと投稿・コメント返信・Redmine リンクはすべて利用可能です）。
