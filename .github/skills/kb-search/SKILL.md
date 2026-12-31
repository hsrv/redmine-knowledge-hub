---
name: kb-search
description: >-
  Search internal knowledge across all configured Redmine projects via
  low-token REST API (no MCP required).
---

# 社内ナレッジ検索 Skill（kb-search）

社内ナレッジハブの軽量 REST API から該当記事を素早く探します（MCP 不要）。

## 手順（低トークン・最小リクエスト）
1. まず `GET <HUB_URL>/api/search?q=<URLエンコード済み語句>&limit=8` で検索する。
2. ヒットしない・言い換えや曖昧な質問のときは、`GET <HUB_URL>/api/index?compact=1`（タイトル・ID・URL のみの超軽量一覧）を取得し、意味的に近い記事を選ぶ。
   ※ それでも見つからない場合のみ、ユーザーに確認してから `GET <HUB_URL>/api/board` を取得する。
3. **回答は該当記事の「タイトル」と「リンク（`<HUB_URL>/?article={id}`）」のみ箇条書きで簡潔に返す。**
   ※ 本文取得（`GET <HUB_URL>/api/articles/{id}`）はトークン節約のため原則行わず、ユーザーから中身の詳細や要約を明示的に求められた場合のみ実行する。
