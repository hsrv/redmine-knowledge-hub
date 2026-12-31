---
name: kb-search
description: >-
  Search internal knowledge across all configured Redmine projects via
  low-token REST API (no MCP required).
---

# 社内ナレッジ検索 Skill（kb-search）

社内ナレッジハブの軽量 REST API から該当記事を素早く探します（MCP 不要）。

## 手順（低トークン・最小リクエスト）
1. **まずはキーワード検索のみ実行（1リクエスト）**:
   `GET <HUB_URL>/api/search?q=<URLエンコード済み語句>&limit=8`
   ※ ここでは **勝手に意味検索（`/api/index`）や全件取得（`/api/board`）を実行しないこと**。
2. **回答フォーマット（タイトル＋リンク＋意味検索の案内）**:
   - 該当記事の **「タイトル」と「リンク（`<HUB_URL>/?article={id}`）」** を箇条書きで簡潔に返す。
   - **意味検索の実施有無を必ず明記**する（例：`検索方法: キーワード検索（意味検索は未実施）`）。
   - 意味検索をまだ実行していない場合は、末尾に **「言い換えや曖昧語も含めて意味検索（全タイトル一覧からの探索）も行いますか？」** と必ず添える。
3. **ユーザーが意味検索を希望した場合のみ**:
   `GET <HUB_URL>/api/index?compact=1`（タイトル・ID・URL のみの超軽量一覧）を取得して意味的に近い記事を選び、`検索方法: 意味検索（/api/index?compact=1）実施済み` と明記してタイトル＋リンクを返す。
   ※ それでも見つからず、ユーザーが承認した場合のみ `GET <HUB_URL>/api/board` を取得する。
4. **本文取得（`GET <HUB_URL>/api/articles/{id}`）** はトークン節約のため原則行わず、ユーザーから中身の詳細や要約を明示的に求められた場合のみ実行する。
