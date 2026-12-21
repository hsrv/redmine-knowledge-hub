---
name: kb-submit
description: >-
  Draft and publish internal knowledge to Redmine Knowledge Hub via REST API
  with cross-project duplicate check (no MCP required).
---

# 重複確認付きナレッジ投稿 Skill（kb-submit）

作業ログや会話内容から、社内トーン（**結論ファースト・箇条書き中心・判断理由（Why）必須**）で記事を下書きし、REST API で重複確認・起票・更新します（MCP 不要・クライアント側 Redmine API キー不要）。

## ワークフロー
1. **書式テンプレート選択**: Redmine の書式設定（`markdown` または `textile`）に合わせて `references/template-markdown.md` または `references/template-textile.md` を参照して下書きを作成する。
2. **重複確認**: `POST <HUB_URL>/api/articles/check-duplicates`（`subject`, `description`, `limit: 5`）を呼び、類似記事の有無を確認する。
3. **更新または新規作成の提案**: 強く重複する既存記事があれば `PUT <HUB_URL>/api/articles/{id}` での追記を推奨する。別切り口なら新規作成を提案する。
4. **承認後の実行**: ユーザー承認後、新規なら `POST <HUB_URL>/api/articles`（サーバー側で定型手順書のみ `team_routine`、それ以外は `team_knowledge` へ自動振り分け）、追記なら `PUT <HUB_URL>/api/articles/{id}` を実行し、閲覧 URL（`<HUB_URL>/?article={id}`）を報告する。
