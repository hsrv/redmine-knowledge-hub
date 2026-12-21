---
name: kb-search
description: >-
  Search internal knowledge across all configured Redmine projects using
  semantic index lookup + full-text REST API (no MCP required).
---

# 社内ナレッジ横断検索 Skill（kb-search）

社内ナレッジハブの軽量 REST API を使い、**生成AIの意味理解（言い換え・曖昧な質問への対応）** と **高速応答** を両立して回答します（MCP 不要・クライアント側 Redmine API キー不要）。

## 実行手順（精度優先 ＆ 2リクエスト完結）
1. **意味ベースで候補を特定**: まず `GET <HUB_URL>/api/index` で全アクティブ記事の軽量カタログ（タイトル・要約・添付ファイル名・URL）を取得し、キーワード一致に縛られず生成AIの意味理解で関連記事を 1〜3 件選ぶ。
   ※ エラーコードやコメント内の詳細語句を探す場合・一覧から見つからない場合は `GET <HUB_URL>/api/search?q=<URLエンコード済み語句>&limit=8`（本文・コメント・添付名横断、OR フォールバック対応）も併用する。
   ※ それでも該当記事が見つからない場合は、勝手に全件取得せず、ユーザーに「全記事データ（`GET <HUB_URL>/api/board`）を取得して詳しく探しますか？（少し時間がかかります）」と確認し、承認された場合のみ `/api/board` を取得して再調査する。
2. **上位 1〜3 件だけ全文取得**: `GET <HUB_URL>/api/articles/{id}` で本文・コメント・UNC パスを確認する。
3. **結論・手順（How）・判断理由（Why）・共有フォルダ UNC パス・記事リンク（`<HUB_URL>/?article={id}`）** を明記して回答する。
