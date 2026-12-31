# REST API 仕様書（MCP 非依存・軽量 REST 設計）

ベース URL 例：`http://127.0.0.1:8080`（本番は IIS 公開 URL。`server.base_path: "/kb"` 設定時は `/kb/api/...` 配下になる）
すべての `/api/*` エンドポイントは `application/json; charset=utf-8`（Gzip 対応）で応答し、IIS 配下では認証ユーザー単位の固定窓レートリミット（`server.rate_limit_rpm`）の対象となる。
また変更系 API（`POST` / `PUT` / `PATCH` / `DELETE`）は CSRF 保護のため、`Sec-Fetch-Site: cross-site`・異なる `Origin`・`application/json` 以外のボディ送信を拒否する。

> [!NOTE]
> 社内環境での MCP 利用制限および運用簡素化のため、Streamable HTTP MCP（`/mcp`）は廃止し、GitHub Copilot Agent Skill（`kb-search` / `kb-submit`）から以下の軽量 REST API を直接呼び出す構成に統一しています。

---

## 1. REST API エンドポイント一覧

| Method | Path | 概要 |
| --- | --- | --- |
| `GET` | `/api/health` | ヘルスチェック（稼働状態・バージョン・デモモード有無） |
| `GET` | `/api/board` | 全設定プロジェクト統合ボードデータ取得（記事一覧・ダッシュボード・スポットライト・スキル・PV） |
| `GET` | `/api/index` | Copilot `kb-search` 向け軽量意味索引カタログ（全アクティブ記事の ID・タイトル・種別・要約・添付ファイル名・URL。本文・コメント除外で高速） |
| `GET` | `/api/search` | 高速横断検索（`?q=...&limit=8&includeArchived=0`、タイトル・本文・コメント・添付ファイル名を対象、AND 0 件時は OR フォールバック） |
| `POST` | `/api/refresh` | インメモリ TTL/SWR キャッシュを即時無効化 |
| `GET` / `POST` | `/api/user/favorites` | ログインユーザーのお気に入り記事 ID 一覧の取得・トグル保存（`data/user_data.json`） |
| `GET` | `/api/articles/{id}` | 記事詳細取得（添付・コメント・関連チケット・まとめ関連一覧）＋ PV +1（1人1日1回、`data/views.json`） |
| `POST` | `/api/articles` | 新規記事・困りごと起票（サーバー側でプロジェクト自動振り分け） |
| `PUT` | `/api/articles/{id}` | 既存記事の更新（ブラッシュアップ用、`lock_version` リトライ付き） |
| `POST` | `/api/articles/check-duplicates` | 2 プロジェクト横断・AI クレジット消費ゼロの一次重複候補抽出 |
| `POST` | `/api/articles/{id}/react` | 「役に立った」のローカル記録・当日取り消し（`data/reactions.json`、複数日履歴保持・1人1日1回・当日取り消し可） |
| `POST` | `/api/articles/{id}/comments` | サイト内ワンストップコメント投稿（困りごと解決フラグ `resolveSos` 対応） |
| `POST` | `/api/articles/{id}/archive` | アーカイブ／アーカイブ解除 |
| `GET` | `/api/attachments/{id}/{filename}` | Redmine 添付ファイルのセキュアプロキシ配信（PDF ビューア用は `?inline=1`） |
| `GET` | `/api/skills/list` | 配布可能な Agent Skill 一覧（内蔵パック＋`copilot_skill_issue_ids` 記事の添付 ZIP） |
| `GET` | `/api/skills/bundle.zip` | チーム公式 Agent Skill ZIP 動的生成ダウンロード（`kb-search`, `kb-submit`） |

---

## 2. 主要エンドポイント詳細

### 2.1 `GET /api/index`（Copilot 意味検索向け軽量カタログ）
生成 AI が言い換えや曖昧な質問から候補記事を特定できるよう、本文・コメントを除いた軽量一覧を返す。

- **Query**: `includeArchived=1`（任意、既定はアーカイブ除外）
- **Response (`200 OK`)**:
  ```json
  {
    "total": 42,
    "items": [
      {
        "id": 1002,
        "projectId": "team_routine",
        "projectBadge": "定型業務",
        "kbType": "手順書",
        "subject": "Coverity 静的解析の実行とトリアージ手順",
        "excerpt": "静的解析ビルドとトリアージの標準手順...",
        "attachments": ["coverity_guide.pdf"],
        "updatedOn": "2026-12-18",
        "url": "https://kb.example.local/?article=1002"
      }
    ]
  }
  ```

### 2.2 `GET /api/search`
エラーコードやコメント内の詳細語句など、全文横断で高速検索する。

- **Query**: `q=<検索語>`（必須）, `limit=8`（任意、既定 8）, `includeArchived=0`（任意）
- **Response (`200 OK`)**:
  ```json
  {
    "query": "LNK1104",
    "total": 2,
    "items": [
      {
        "id": 2003,
        "projectId": "team_knowledge",
        "kbType": "業務メモ",
        "subject": "VS2022 ビルド時の LNK1104 エラー対処",
        "excerpt": "...",
        "score": 18,
        "url": "https://kb.example.local/?article=2003",
        "redmineUrl": "https://redmine.example.local/issues/2003"
      }
    ]
  }
  ```

### 2.3 `POST /api/articles/check-duplicates`
新規起票前に全対象プロジェクト（アーカイブ除く）から類似候補を高速抽出する。

- **Request**:
  ```json
  {
    "subject": "Coverity 静的解析の実行手順",
    "description": "cov-build と cov-analyze を使った解析方法",
    "tags": ["Coverity"],
    "limit": 8
  }
  ```
- **Response (`200 OK`)**:
  ```json
  {
    "decisionModel": "microsoft-decision-1-1",
    "candidates": [
      {
        "id": 1002,
        "projectId": "team_routine",
        "projectBadge": "定型業務",
        "kbType": "手順書",
        "emoji": "🔧",
        "subject": "Coverity 静的解析の実行とトリアージ手順",
        "excerpt": "...",
        "score": 0.68,
        "reasons": ["タイトル類似度 58%"],
        "redmineUrl": "https://redmine.example.local/issues/1002"
      }
    ]
  }
  ```

### 2.4 `POST /api/articles`
- **Request**:
  ```json
  {
    "subject": "SampleApp ビルド時の LNK1104 エラーについて",
    "description": "VS2022 移行後に発生しました。",
    "kbType": "困りごと",
    "isRoutine": false
  }
  ```
- **Response (`201 Created`)**: `{ "id": 3001 }`
- **ルーティング強制**: `kbType === "手順書" && isRoutine === true` のときのみ `team_routine`、それ以外は `team_knowledge` へサーバー側で振り分ける。

### 2.5 `POST /api/articles/{id}/react`
ローカル `data/reactions.json` に「役に立った」を記録する（Redmine への書き込みは行わない）。

- **Request**: `{}`（`Content-Type: application/json`）
- **Response (`200 OK`)**:
  ```json
  {
    "added": true,
    "helpfulCount": 7,
    "reactions": {
      "helpfulCount": 7,
      "daily": { "tanaka": "2026-12-18" },
      "history": { "tanaka": ["2026-12-15", "2026-12-18"] }
    }
  }
  ```
  同日に同じユーザーが再度呼んだ場合はトグル（当日取り消し）として `"added": false` を返し、過去日の履歴を残したままカウントを `-1` する。日付が変われば再度 `+1` できる。

### 2.6 `POST /api/articles/{id}/comments`
- **Request**:
  ```json
  { "notes": "x64 構成で app-core を先にビルドすると解消します。", "resolveSos": true }
  ```
- **Response (`201 Created`)**:
  ```json
  {
    "journals": [ ... ],
    "statusName": "解決済み",
    "statusKind": "resolved"
  }
  ```
