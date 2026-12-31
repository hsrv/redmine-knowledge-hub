---
name: kb-submit
description: >-
  Draft and publish internal knowledge to Redmine Knowledge Hub via REST API
  with duplicate check using the hub's configured text format (no MCP required).
---

# ナレッジ投稿・更新 Skill（kb-submit）

作業ログや会話内容から記事を下書きし、重複確認のうえ REST API で起票・更新します（MCP 不要）。

## ワークフロー
1. **使用記法の確認**: `GET <HUB_URL>/api/health` の `textFormatting`（`textile` または `markdown`）を確認し、**必ずその記法**で下書きを作成する（`references/template-textile.md` または `references/template-markdown.md` を参照。`textile` の場合は `h2.` / `*` / `<pre><code>` を使い Markdown 記法を混ぜないこと）。不要な項目は省き、自然な構成で簡潔にまとめる。
2. **重複確認**: `POST <HUB_URL>/api/articles/check-duplicates`（`subject`, `description`, `limit: 5`）を呼び、類似記事の有無を確認する。
3. **更新または新規作成の提案**: 強く重複する既存記事があれば `PUT <HUB_URL>/api/articles/{id}` での追記を提案する。別切り口なら新規作成を提案する。
4. **承認後の実行**: ユーザー承認後、新規なら `POST <HUB_URL>/api/articles`（サーバー側で定型手順書のみ `team_routine`、それ以外は `team_knowledge` へ自動振り分け）、更新なら `PUT <HUB_URL>/api/articles/{id}` を実行し、記事リンク（`<HUB_URL>/?article={id}`）を返す。
