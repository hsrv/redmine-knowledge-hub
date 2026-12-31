# Redmine Knowledge Hub

Redmine（標準チケット機能）を単一データソースとし、**Zenn 風シンプル UI** と **関係基点・SECI モデル**、**GitHub Copilot App 連携（MCP 不要の軽量 REST API・重複投稿ブロック）**、**PDF スライドビューア**、**Microsoft Teams 定期棚卸し通知**を単一 `.exe` バイナリに統合した社内ナレッジサイトです。

## 主な特徴
- **RDB 不要・マルチプロジェクト統合**: `config.yaml` に定義した複数プロジェクト（例：`team_routine`［定型業務］・`team_knowledge`［ナレッジ］）を並列取得・`singleflight`＋SWR キャッシュで統合表示。記事本体・コメント・添付の正本は 100% Redmine に保持し、補助メタデータ（`data/views.json`・`data/reactions.json`・`data/user_data.json`）のみローカル JSON（日次 7 世代 `.bak` ローテーション＋破損時自動復旧付き）で管理するため、RDB 構築なしで Redmine の更新履歴を汚さず運用できます。
- **Zenn 風シンプル UI ＆ ダークモード**: カード一覧、`定型業務` バッジ、4 タブ（新着 / お気に入り / 困りごと / まとめ）、右サイドバー（今月のスポットライト・回答待ちの困りごと）、インクリメンタル 2 プロジェクト横断検索（記事閲覧中はコマンドパレット／ドロップダウン表示）、別ページの詳細検索（`?view=search`）、ダッシュボード（`?view=dashboard`）、ライト／ダークモード切替。
- **Redmine 記事詳細の強化**: スケルトン即時表示、Zenn 風左スティッキーアクションレール（👍 / ★ / URL / 💬）、Markdown / Textile 両対応（`redmine.text_formatting` で切替・XSS サニタイズ済み）、`{{toc}}`・`{{collapse(...)}}`・`{{article(xx)}}` マクロ対応、見出しからの自動目次（TOC）、本文内画像ライトボックス・検索語ハイライト、2 プロジェクト横断チケットリンク（`#1234` / URL）・コメント自動リンク＆`Ctrl+Enter` 送信、UNC パスワンクリックコピー、本文下の添付ファイル一覧 ＆ 遅延ロード対応 `pdfjs-dist` PDF ビューア（縦スクロール遅延描画・`isEvalSupported: false`, `enableScripting: false`）、タイトルからの記事アイコン自動判定。
- **まとめナレッジ・関連チケット自動連携**: Redmine 親子チケット（`parent.id`）とカスタムフィールド（`kb_summary_ids`）を統合し、右サイドバーに「関連ナレッジ」（現在地ハイライト付き）と「関連チケット」（SPA 遷移）を自動生成。
- **SECI ＆ 関係基点機能**: 日替わり複数日履歴対応・当日取り消し可能な「役に立った（👍）」、サイト内ワンストップコメント返信（困りごと解決チェック付き）、困りごと投稿（リアルタイム重複サジェスト付き）、半期（上期／下期）リセット＋歴代最高レベル保持の無限レベル 6 種バッジ（丸形メダル枠）、バッジ別グルーピングの今週のレベルアップ、30 日フロー 5 KPI 連動 6 ヶ月推移グラフ、折りたたみ式の Redmine 時代との導入前後比較。
- **GitHub Copilot App 連携（MCP 不要）＆ 重複投稿防止**: `ghapp://session/new` ディープリンク、軽量意味索引 API（`GET /api/index`）＋全文検索 API（`GET /api/search`）＋重複候補 API（`POST /api/articles/check-duplicates`）による Agent Skill パック配布（`/api/skills/bundle.zip`）、および Copilot App 1 ボタン自動導入機能。
- **Teams 週次ダイジェスト・PV お祝い通知・月次レポート CLI**: `-notify-digest` / `-notify-digest-dry-run` で Adaptive Card v1.4（5 KPI サマリー・新着・今週のレベルアップ・回答待ちの困りごと・今月よく見られた記事）を Microsoft Teams Workflows Webhook へ送信。100 / 500 / 1000 PV 到達時のお祝い通知および `-monthly-report`（Markdown / CSV）出力にも対応。

## ドキュメント一覧
- [REQUIREMENTS.md](REQUIREMENTS.md): 要件定義書
- [DESIGN.md](DESIGN.md): 基本設計・アーキテクチャ・データ・セキュリティ・UI/UX 設計書
- [docs/API_AND_MCP_SPEC.md](docs/API_AND_MCP_SPEC.md): REST API 仕様書（MCP 非依存設計）
- [docs/USER_FLOWS_AND_USE_CASES.md](docs/USER_FLOWS_AND_USE_CASES.md): 画面動線・利用者／管理者ユースケース一覧
- [docs/OPERATIONS_GUIDE.md](docs/OPERATIONS_GUIDE.md): Redmine 準備・IIS 配備・Teams 通知・スキル配布 運用ガイド
- [docs/PRODUCTION_PILOT_GUIDE.md](docs/PRODUCTION_PILOT_GUIDE.md): 本番環境トライアル・段階導入手順書

## クイックスタート

### 1. ビルド（単一 `.exe` 作成）
```powershell
.\build.ps1
```

### 2. デモモード起動（Redmine 不要）
```powershell
.\redmine-knowledge-hub.exe -demo
```
ブラウザで `http://127.0.0.1:8080` を開きます。

### 3. 本番 Redmine 連携
```powershell
# Redmine から config.yaml の雛形を UTF-8 で自動生成（-out 推奨）
$env:REDMINE_API_KEY = "your-api-key"
.\redmine-knowledge-hub.exe -discover-redmine -redmine-url "https://redmine.example.local" -projects "team_routine,team_knowledge" -out config.yaml

# 接続・設定チェック ＆ バージョン確認
.\redmine-knowledge-hub.exe -check-config -config config.yaml
.\redmine-knowledge-hub.exe -version

# 起動（IIS サブパス公開時は config.yaml で server.base_path: "/kb" を指定可）
.\redmine-knowledge-hub.exe -config config.yaml
```

> **バックアップ・サーバー移行時の対象**：記事・コメント・添付はすべて Redmine 側にあるため、本アプリ側のバックアップ／移行対象は **`config.yaml` と `data/` フォルダ**（`views.json` / `reactions.json` / `user_data.json`）のみです。万一 JSON ファイルが破損した場合は自動で `.corrupt.*` に退避し、最新の `.bak` から自動復旧します。

### 4. Teams 定期棚卸し通知 ＆ 月次レポート CLI
```powershell
# Teams 週次ダイジェスト（ドライラン / 本番送信）
.\redmine-knowledge-hub.exe -config config.yaml -notify-digest-dry-run
$env:DIGEST_WEBHOOK_URL = "https://..."
.\redmine-knowledge-hub.exe -config config.yaml -notify-digest

# 月次レポート出力（Markdown / CSV）
.\redmine-knowledge-hub.exe -config config.yaml -monthly-report -months 6 -format md
.\redmine-knowledge-hub.exe -config config.yaml -monthly-report -months 6 -format csv
```

## 使用 OSS（Third-Party Open Source Software）

外部依存を最小限に絞り、社内閉域網で外部 CDN なしで動作します。

| OSS 名 | 用途 | 区分 | ライセンス |
| --- | --- | --- | --- |
| [Go](https://go.dev/) | バックエンドサーバー・単一バイナリ（標準ライブラリ中心） | ランタイム / ビルド | BSD-3-Clause |
| [gopkg.in/yaml.v3](https://github.com/go-yaml/yaml) | `config.yaml` の YAML パース | バックエンド依存 | MIT / Apache-2.0 |
| [pdfjs-dist](https://github.com/mozilla/pdf.js) | セルフホスト PDF スライドビューア | フロントエンド依存 | Apache-2.0 |
| [TypeScript](https://www.typescriptlang.org/) | フロントエンド型チェック・実装 | ビルド時のみ | Apache-2.0 |
| [Vite](https://vite.dev/) | フロントエンドバンドル（`go:embed` 同梱） | ビルド時のみ | MIT |

## ライセンス

[MIT License](LICENSE)
