# Redmine Knowledge Hub 基本設計書（DESIGN.md）

## 1. システムアーキテクチャ

```mermaid
flowchart LR
  User["社内ユーザー (Browser / Copilot App)"] -->|Windows認証| IIS["IIS (URL Rewrite + ARR)"]
  IIS -->|"HTTP + X-Remote-User (127.0.0.1)"| Go["redmine-knowledge-hub.exe (Go + go:embed)"]
  Go -->|"REST API (並列取得 + SWRキャッシュ)"| Redmine["社内 Redmine (複数プロジェクト)"]
  Go -->|"ローカル補助データ (data/ 7日.bak+自動復旧)"| Local["data/views.json / reactions.json / user_data.json"]
  Task["Windows タスクスケジューラ"] -->|"-notify-digest / -monthly-report"| Go
  Go -->|"Adaptive Card v1.4"| Teams["Microsoft Teams Workflows"]
```

### 1.1 ディレクトリ構成
| パス | 責務 |
| --- | --- |
| `cmd/server/main.go` | CLI エントリポイント（Web サーバー＋終了時 `Flush()`、`-demo`、`-version`、`-check-config`、`-discover-redmine -out`、`-notify-digest`、`-monthly-report`） |
| `web_embed.go` | `//go:embed all:web/dist` によるフロントエンド静的ファイル埋め込み |
| `internal/config/` | `config.yaml` 読み込み・環境変数上書き・バリデーション・起票ルーティング・`data/` パス解決 |
| `internal/cache/` | ジェネリック `TTLCache[T]`（`singleflight`・Stale-While-Revalidate・世代管理） |
| `internal/model/` | フロント・バックエンド共通ドメインモデル（`Article`, `BoardData`, `ArticleDetail`, `DashboardData`, `Spotlight` 等） |
| `internal/redmine/` | マルチプロジェクト並列クライアント、`detailCache` / `journalCache`、`lock_version` リトライ、マッパー、タイトル絵文字自動判定、ダッシュボード／半期無限レベルバッジ集計、類似候補抽出、デモストア、診断・自動設定生成 |
| `internal/views/` | Redmine 更新日時を汚さない軽量 PV カウンター（1人1日1PV重複除外・月別／記事別月別 PV・400ms デバウンス原子的保存＋7日 `.bak`＋破損時自動復旧） |
| `internal/reactions/` | Redmine 更新履歴を汚さないローカル「役に立った」ストア（複数日履歴 `history`・当日取り消し可・`user_login_map` 名寄せ・400ms デバウンス原子的保存＋7日 `.bak`＋破損時自動復旧） |
| `internal/userdata/` | ユーザー別お気に入り永続化ストア（`user_data.json`・`user_login_map` 名寄せ・400ms デバウンス原子的保存＋7日 `.bak`＋破損時自動復旧） |
| `internal/server/` | HTTP ルーター、`base_path` 対応、セキュリティヘッダー、CSRF 保護、IIS プロキシ認証、ユーザー単位レートリミット、Gzip 圧縮、派生ボードキャッシュ、軽量意味索引・検索 API、Skill ZIP 動的生成 |
| `internal/digest/` | Teams Adaptive Card v1.4 生成（週次ダイジェスト・100/500/1000 PV お祝い通知）・Webhook 送信 |
| `internal/report/` | 月次 KPI・活動推移レポート生成（Markdown / CSV） |
| `web/src/` | TypeScript + Vite SPA（`main.ts`, `api.ts`, `parser.ts`, 動的インポート `pdfViewer.ts`, `icons.ts`, `style.css`） |

---

## 2. データ設計（Redmine マッピング ＆ ローカル永続化）

### 2.1 マルチプロジェクト統合・Journal 補完・起票ルーティング
- `config.yaml` の `projects[]` に列挙された全プロジェクトから `GET /issues.json?project_id=...&status_id=*&include=attachments` を最大 4 並列でページネーション取得し、SWR キャッシュ経由で 1 つの `BoardData` へ統合する。
- Redmine 一覧 API は `journals` を返せないため、直近 185 日以内の更新記事は `journalCache`（`updated_on` キー）経由で補完し、本番環境でもコメント活動件数・`First Responder`・Journal ベースの `Doc Maintainer` を正確に集計する。
- 新規起票 API（`POST /api/articles`）はクライアントからの `project_id` 指定を信用せず、`config.ResolveCreateProject(kbType, isRoutine)` でサーバー側強制ルーティングを行う：
  - `kbType == "手順書" && isRoutine == true` → `create_routing.routine_procedure_project`（`team_routine`）
  - それ以外 → `create_routing.default_project`（`team_knowledge`）

### 2.2 Redmine カスタムフィールド仕様
Redmine 側に必須プラグインはなく、以下のカスタムフィールドのみ使用する（未作成でも Phase 1 読み取り・検索・ローカルリアクション・お気に入りは動作する）。

| CF 名 | 型 | 格納形式・仕様 |
| --- | --- | --- |
| `kb_type` | リスト / テキスト | `手順書` / `業務メモ` / `困りごと` / `まとめ`（未設定時はトラッカー名 → プロジェクト既定値へフォールバック） |
| `kb_emoji` | テキスト | 任意。絵文字 1 文字（未設定時は `AutoEmojiForArticle` がタイトルキーワードと種別から自動判定） |
| `kb_summary_ids` | テキスト | 任意まとめの子チケット ID 列（例：`2001,2002,1001,2006`） |
| `kb_reactions_json` | 長いテキスト | **新規作成不要**（後方互換のみ：既存の値がある記事は初回読み込み時にローカル `reactions.json` へ自動シード） |

### 2.3 ローカル永続化ファイル（Redmine 非汚染・`data/` 集約）
既定では `config.yaml` と同じ場所の `data/` 配下（`server.data_dir` で変更可）に保存され、400ms デバウンス原子的書き込み＋7 日分 `.bak` ローテーション＋破損時 `.corrupt.*` 退避＆最新 `.bak` 自動復旧を備える。

| ファイル（設定キー） | 役割 |
| --- | --- |
| `data/views.json`（`server.views_file`） | 記事別累計 PV・月別 PV・記事別月別 PV（`articleMonthly`）・1人1日1PV重複除外・PV お祝い通知済みマイルストーン |
| `data/reactions.json`（`server.reactions_file`） | 記事別「役に立った」カウント・複数日ユーザー履歴（`daily` / `history`・当日取り消し可・`user_login_map` 名寄せ） |
| `data/user_data.json`（`server.user_data_file`） | ユーザー別お気に入り記事 ID リスト（`user_login_map` 名寄せ） |

### 2.4 本文パーサー（Markdown / Textile）
- `redmine.text_formatting` に `"markdown"`（既定）または `"textile"` を指定する。
- `web/src/parser.ts` は入力全文を先に HTML エスケープしたうえで、Markdown または Redmine 互換 Textile（`h1.`〜`h4.`, `*`/`#` ネストリスト, `<pre><code>`, `bq.`, テーブル `|_. |`, `"text":url`, `!img!`, `{{thumbnail(...)}}`, `{{toc}}`, `{{collapse(...)}}`, `{{article(xx)}}`, `#ID` チケットリンク, UNC パス）を安全に描画する。
- `{{toc}}` がない記事でも `h1`〜`h3` 見出しが存在すれば右サイドバーの目次（TOC）を自動生成する。

### 2.5 長期未更新（`isStaleByAge`）と導入前後比較
```text
isStaleByAge = !archived && (now - issue.updated_on >= redmine.stale_days)
```
- 詳細検索の「1年以上未更新のみ」フィルタおよび記事詳細の静かな注意バナーに利用する。
- ダッシュボードの「導入前（Redmine 単独）vs 導入後（月平均）」比較は `server.launch_month`（`"YYYY-MM"`）を設定した場合に表示され、UI 上はデフォルト折りたたみ（`<details>`）で最下部に配置する。

### 2.6 まとめナレッジ統合アルゴリズム
1. 全記事の `parent.id` を逆引きし、子を持つ親記事に `childIds`（ID 昇順）を付与。
2. `kb_summary_ids` を `manualSummaryIds`（指定順維持）として解析。
3. `orderedChildren = unique(childIds + manualSummaryIds)` により、親・子ともに右サイドバーの「関連ナレッジ」（順不同の辞書・手順のどちらにも使えるフラット一覧＋現在地ハイライト）を自動生成する。

### 2.7 一次重複候補抽出（AI クレジット消費ゼロ）
`internal/redmine/similarity.go` にてアーカイブ除外後の全プロジェクト記事を対象に以下の重み付けスコア（`0.0`〜`1.0`）を算出して上位 5〜10 件を返す：
- タイトル文字バイグラム Jaccard 係数（部分一致ブーストあり）：最大 `0.55`
- 共通タグ一致率：最大 `0.25`
- 本文・タイトルの単語トークン一致率：最大 `0.20`
- 全文バイグラム Jaccard 係数：最大 `0.25`

---

## 3. セキュリティ設計

| 脅威 | 対策 |
| --- | --- |
| **API キー漏洩** | Redmine API キーは環境変数 `REDMINE_API_KEY` または `config.yaml` のみで保持。フロントエンド・添付 URL・Copilot スキルへ一切露出しない |
| **XSS（本文・マクロ・添付）** | `parser.ts` で全入力を先に HTML エスケープしてから安全な構造のみ描画。リンクスキームは `http(s)/mailto/ghapp/相対` に限定。添付プロキシは安全画像と `?inline=1` の PDF 以外すべて `Content-Disposition: attachment` を強制 |
| **PDF.js 経由のコード実行** | セルフホスト `pdfjs-dist` v6 を使用し、`isEvalSupported: false`・`enableScripting: false` を強制。HTTP レスポンスに `Content-Security-Policy: default-src 'self'; script-src 'self'; ...; object-src 'none'; frame-ancestors 'none'` を付与 |
| **SSRF** | `LiveClient.validateRedmineURL` による Scheme/Host 一致検証＋`CheckRedirect` による 3xx リダイレクト追跡禁止 |
| **CSRF（Windows 認証環境）** | `csrfMiddleware` により変更系 `/api/*` の `Sec-Fetch-Site: cross-site`・異なる `Origin`・`application/json` 以外のボディ送信を遮断 |
| **認証ヘッダー偽装** | `X-Remote-User` は `r.RemoteAddr` が `server.trusted_proxies`（既定 `127.0.0.1`, `::1`）に含まれる場合のみ受理し、`DOMAIN\user` のドメイン部を除去 |
| **競合更新・過剰負荷** | 更新系 API は記事単位ミューテックス＋`lock_version` 楽観ロック＋HTTP 409 時最大 3 回リトライ。`/api/*` にユーザー単位の固定窓レートリミッター（`StripPrefix` 内側で動作）を適用 |

---

## 4. フロントエンド UI/UX デザイン・パフォーマンス設計

- **カラーシステム（WCAG AA+ ＆ ダークモード）**: ライトモードはギャラリー白（`#ffffff`）＋スレート背景（`#f6f8fa`）＋単一アクセント（`#0369a1`）。ヘッダーからダークモード（`[data-theme="dark"]`）へ切替可能。
- **タイポグラフィ 3 サイズ規律**: 本文エリアは `--text-heading`（18px）・`--text-body`（15px）・`--text-sm`（13px）の 3 段階を基準とし、記事本文は `max-width: 65ch`、数値は `tabular-nums`。
- **フラットな情報階層と Zenn 風アクション配置**: 記事詳細では左スティッキーレール（👍 / ★ / URL / 💬）、中央にスケルトン即時表示＋本文＋画像ライトボックス＋添付/PDF（本文下）、右に「関連ナレッジ」「関連チケット」「目次」を配置。
- **初期ロード最適化とアクセシビリティ**: `pdfViewer`（`pdfjs-dist`）の動的インポートにより初回 JS を約 97 KB（gzip 27 KB）に抑制、PDF 縦スクロールは `IntersectionObserver` 遅延描画、検索 120ms デバウンス＋部分 DOM 更新、記事閲覧中のコマンドパレット検索、Gzip 圧縮＋`assets/*` の `immutable` キャッシュ、`@media (prefers-reduced-motion: reduce)` 対応。
