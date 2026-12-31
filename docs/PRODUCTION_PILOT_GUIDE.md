# 本番環境トライアル・導入手順書（PRODUCTION_PILOT_GUIDE.md）

既存の社内 Redmine を壊さずに、**最小 5 分の読み取りテスト → 段階的な本番導入 → AI（GitHub Copilot Skill）連携** まで進めるための手順書です。

---

## 全体ステップ（安全に段階導入する順番）

| Phase | 所要時間 | Redmine 変更 | やること |
| --- | :---: | :---: | --- |
| **Phase 1: 手元で読み取り試用** | 5 分 | **なし** | 自分の PC から本番 Redmine に接続し、閲覧・検索・PDF 表示を確認 |
| **Phase 2: 書き込み機能の有効化** | 10 分 | CF 最大 3 種 | 種別・絵文字・まとめ・アーカイブ・困りごと解決を有効化 |
| **Phase 3: 社内サーバー本番配置** | 15 分 | なし | Windows Server + IIS（Windows 認証）＋サービス化 |
| **Phase 4: AI（Copilot Skill）連携** | 5 分 | なし | チームへのスキル配布（MCP 不要・`git pull` ゼロ設定推奨） |

> [!TIP]
> **最短で試したい場合（Phase 1 + Phase 4 のみ・Redmine 無改造・IIS 不要・MCP 不要）**
> 1. Phase 1 の手順で手元 PC から `.\redmine-knowledge-hub.exe -config config.yaml -listen 127.0.0.1:8080` を起動します。
> 2. ブラウザで `http://127.0.0.1:8080` を開き、右上 **「投稿する → Copilot スキル設定」** から **「Copilot App で自動導入する」** を押すと、Copilot がスキル ZIP の取得・配置・API 接続確認まで自動実行します（MCP やクライアント側の Redmine API キー設定は不要です）。
> 3. **安全に試すための注意点**：
>    - `kb-search`（`GET /api/search` / `GET /api/articles/{id}`）は本番 Redmine を一切変更しません。
>    - `kb-submit` で起票・更新を実行すると本番 Redmine へ実際に反映されるため、書き込みテストはテスト用プロジェクトを指定してください。
>    - `-discover-redmine` が自動生成した `projects[].label` は Redmine 上のプロジェクト表示名と一致させる必要があるため、試用時は変更せずそのまま使ってください。
>    - 本番 Redmine のテキスト書式が Textile の場合は、`config.yaml` の `redmine.text_formatting` を `"textile"` に変更してください（既定は `"markdown"`）。

---

## Phase 1：まず手元 PC から本番 Redmine に繋いで試す（5 分・無改造）

Redmine 側のカスタムフィールドを **1 つも作らなくても**、一覧・検索・詳細閲覧・添付/PDF 表示はそのまま動きます。

### 1.1 Redmine API キーの取得
1. 本番 Redmine にログインし、右上の **「個人設定」** を開く。
2. 右側の **「API アクセスキー」→「表示」** でキーをコピーする。
   ※ 管理画面 →「設定」→「API」で **「REST による Web サービスを有効にする」** が ON になっていること。

### 1.2 `config.yaml` を自動生成して接続テスト
PowerShell で `redmine-knowledge-hub.exe` があるフォルダへ移動し、以下を実行します（URL とプロジェクト識別子は本番の値に置き換えてください）。

```powershell
$env:REDMINE_API_KEY = "コピーしたAPIキー"

# 1. Redmine のプロジェクト・トラッカー・ステータス・CF を自動検出して config.yaml を UTF-8 で生成
.\redmine-knowledge-hub.exe -discover-redmine `
  -redmine-url "https://your-redmine.example.local" `
  -projects "project_a,project_b" -out config.yaml

# 2. 接続・権限・設定の自動診断（すべて OK になるか確認）
.\redmine-knowledge-hub.exe -check-config -config config.yaml
```

### 1.3 ローカル起動してブラウザ確認
```powershell
.\redmine-knowledge-hub.exe -config config.yaml -listen 127.0.0.1:8080
```
ブラウザで `http://127.0.0.1:8080` を開き、以下を確認します。
- 本番 Redmine のチケットが一覧・検索・詳細で表示されるか
- 添付ファイル（PDF・画像・Excel）のダウンロードや PDF プレビューが開くか
- 既存 Redmine のデータには一切書き込まれません（ボタンを押さない限り読み取り専用）

---

## Phase 2：フル機能（種別・まとめ・アーカイブ）を有効化する

Phase 1 で表示が確認できたら、Redmine の管理画面で **カスタムフィールド最大 3 つ** を作成します（プラグイン不要）。
※「役に立った」カウント・閲覧数（PV）・お気に入りはサーバー側の `data/` 配下のローカル JSON（`data/reactions.json` / `data/views.json` / `data/user_data.json`、7 日分 `.bak`＋破損時自動復旧付き）で管理するため、Redmine 側にリアクション用 CF を作る必要はありません。

### 2.1 Redmine カスタムフィールド作成（対象：チケット、対象プロジェクトを選択）

| 名前 | 形式 | 選択肢 / 用途 | 必須度 |
| --- | --- | --- | :---: |
| `kb_type` | リスト | `手順書`, `業務メモ`, `困りごと`, `まとめ` | 推奨 |
| `kb_emoji` | テキスト | 記事アイコン絵文字 1 文字（未設定時はタイトルから自動判定） | 任意 |
| `kb_summary_ids` | テキスト | まとめ記事に含める子チケット ID（例：`101,102,103`） | 任意 |

作成後、もう一度 `-discover-redmine` を実行すると、各カスタムフィールドの ID やステータス ID（`archive_status_id` / `resolved_status_id`）が `config.yaml` へ自動反映されます。

### 2.2 ユーザー名義・バッジ名寄せの設定（任意）
Redmine 上の更新者・作成者を実ユーザー名義にしたい場合は、`config.yaml` の `redmine:` セクションを調整します。

```yaml
redmine:
  switch_user_enabled: true # API キー発行ユーザーが Redmine 管理者権限の場合のみ有効
  user_login_map:
    # IIS ログイン名（ドメイン除く）: Redmine 表示名またはログイン名
    sato: "佐藤 健太"
```
※ `switch_user_enabled: false` のままでも運用可能です（その場合 Redmine 上の作成者はサービスアカウントになり、サイト内のお気に入り・閲覧数・リアクションは IIS ユーザーごとに管理されます）。

---

## Phase 3：社内サーバー（Windows Server + IIS）へ本番配置

1. サーバーの任意フォルダ（例：`C:\Apps\redmine-knowledge-hub\`）へ以下 2 ファイルだけをコピーします（Node.js / Go / DB 不要）。
   - `redmine-knowledge-hub.exe`
   - `config.yaml`
2. **IIS の設定（URL Rewrite + ARR + Windows 認証）**:
   - サイトで **Windows 認証を有効化**（匿名認証は無効化）し、アプリプールを `.NET CLR v4.0`（統合パイプライン）に設定。
   - [iis/App_Code/RemoteUserHeaderModule.cs](iis/App_Code/RemoteUserHeaderModule.cs) を IIS サイトルートの `App_Code\` フォルダへコピー（URL Rewrite の `BeginRequest` では `{LOGON_USER}` が空になるため、`PostAuthenticateRequest` で `X-Remote-User` を設定します）。
   - [iis-web.config.example](iis-web.config.example) を `web.config` として配置（`allowDoubleEscaping="true"` を忘れないこと）。
   - `config.yaml` の `server.public_url` を公開 URL（例：`https://kb.example.local`）、`server.trusted_proxies` を `["127.0.0.1", "::1"]` に設定（サブパス公開時は `server.base_path: "/kb"` も指定可）。
   - 稼働後のバックアップ・サーバー移行対象は **`config.yaml` と `data/` フォルダ** です。
3. **Windows サービス登録（NSSM 例）**:
   ```powershell
   nssm install RedmineKnowledgeHub "C:\Apps\redmine-knowledge-hub\redmine-knowledge-hub.exe" "-config C:\Apps\redmine-knowledge-hub\config.yaml"
   nssm set RedmineKnowledgeHub AppEnvironmentExtra "REDMINE_API_KEY=your-redmine-api-key"
   nssm start RedmineKnowledgeHub
   ```
4. **Teams 週次ダイジェスト / 100 PV 通知（任意）**:
   - Teams Workflows の Webhook URL を `DIGEST_WEBHOOK_URL` 環境変数（または `config.yaml` の `digest.webhook_url`）に設定。
   - 週次通知は Windows タスクスケジューラで `.\redmine-knowledge-hub.exe -config config.yaml -notify-digest` を定期実行。

---

## Phase 4：AI（GitHub Copilot Skill）連携のセットアップ（MCP 不要）

MCP サーバーは不要です。スキルから本サイトの高速 REST API（`GET /api/index`, `GET /api/search`, `GET /api/articles/{id}` 等）を直接呼び出します（クライアント側への Redmine API キー設定も不要）。

### 4.1 最も簡単な配布方法（推奨：共通 Git リポジトリ同梱）
メンバー全員が使う共通の Git リポジトリに以下 2 ファイルをコミットしておけば、**`git pull` するだけでセットアップ完了**になります。

1. `.github/skills/kb-search/SKILL.md`
2. `.github/skills/kb-submit/SKILL.md`

### 4.2 個人 PC へ 1 クリックで導入する場合
1. 稼働中サイトの右上 **「投稿する → Copilot スキル設定」** を開く。
2. **「Copilot App で自動導入する」** を押すと、Copilot が `bundle.zip` の取得・`.github/skills/`（または `%USERPROFILE%\.copilot\skills\`）への展開・`GET /api/health` 疎通確認まで自動実行します。
3. 手動で配置する場合は、同モーダルから `ZIP` をダウンロードして上記フォルダへ展開してください。
