package server

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

// BuildAgentSkillBundleZip generates a ready-to-use ZIP containing team Agent Skills
// (kb-search and kb-submit) powered by fast REST APIs (no MCP required).
func BuildAgentSkillBundleZip(cfg *config.Config, baseURL string) ([]byte, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = cfg.Server.PublicURL
	}
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}

	var projLines []string
	for _, p := range cfg.Projects {
		role := "ナレッジ（非定型手順書・業務メモ・困りごと・まとめ）"
		if p.IsRoutine {
			role = "定型業務手順書（公式定型フロー）"
		}
		projLines = append(projLines, fmt.Sprintf("- `%s`（%s）: %s", p.ID, p.Label, role))
	}
	projSummary := strings.Join(projLines, "\n")

	searchSkill := fmt.Sprintf(`---
name: kb-search
description: >-
  Search internal knowledge across all configured Redmine projects (%s)
  using semantic index lookup + full-text REST API (no MCP required).
---

# 社内ナレッジ横断検索 Skill（kb-search）

社内ナレッジハブ（%s）の軽量 REST API を使い、**生成AIの意味理解（言い換え・曖昧な質問への対応）** と **高速応答** を両立して回答します（MCP 不要・クライアント側 Redmine API キー不要）。

## 対象プロジェクト
%s

## 接続先（REST API）
- 全記事軽量カタログ（意味検索用・本文抜粋＆添付名付き）: `+"`GET %s/api/index`"+`
- 本文・コメント横断検索（エラーコード・細かい語句用）: `+"`GET %s/api/search?q=<URLエンコード済み語句>&limit=8`"+`
- 記事詳細取得（全文・コメント・添付）: `+"`GET %s/api/articles/{id}`"+`

## 実行手順（精度優先 ＆ 2リクエスト完結）
1. **意味ベースで候補を特定（推奨・1リクエスト）**:
   まず `+"`GET %s/api/index`"+` で全アクティブ記事の軽量一覧（タイトル・要約・添付ファイル名）を取得し、**キーワード一致に縛られず生成AIの意味理解で関連しそうな記事を 1〜3 件選ぶ**。
   `+"```powershell"+`
   Invoke-RestMethod "%s/api/index" -UseDefaultCredentials
   `+"```"+`
   ※ エラーコードや特定コマンドなど記事本文・コメント深部に埋もれた語句を探す場合や、一覧から見つからない場合は `+"`GET %s/api/search?q=...`"+` も併用する。
   ※ **それでも該当記事が見つからない場合は、勝手に全件取得せず、ユーザーに「全記事データ（`+"`GET %s/api/board`"+`）を取得して詳しく探しますか？（少し時間がかかります）」と確認し、承認された場合のみ `+"`/api/board`"+` を取得して再調査する。**
2. **選んだ上位 1〜3 件だけ全文取得**:
   `+"`GET %s/api/articles/{id}`"+` で本文・コメント・UNC パスを確認する。
3. **回答フォーマット**:
   **結論・手順（How）・判断理由（Why）・共有フォルダUNCパス・記事リンク（%s/?article={id}）** を整理して回答する。
`,
		cfg.Server.DisplayTitle(),
		baseURL,
		projSummary,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
	)

	submitSkill := fmt.Sprintf(`---
name: kb-submit
description: >-
  Draft and publish internal knowledge to Redmine Knowledge Hub via REST API
  with cross-project duplicate check (no MCP required).
---

# 重複確認付きナレッジ投稿 Skill（kb-submit）

作業ログや会話内容から、社内トーン（**結論ファースト・箇条書き中心・判断理由（Why）必須**）で記事を下書きし、REST API で重複確認・起票・更新します（MCP 不要）。

## 対象プロジェクトと自動振り分けルール
%s
- **定型業務の手順書のみ** `+"`%s`"+`（`+"`isRoutine: true, kbType: \"手順書\"`"+`）
- **それ以外（非定型手順書・業務メモ・困りごと・まとめ）**は `+"`%s`"+` へサーバー側で自動振り分け

## 高速ワークフロー

### Step 1: 重複確認（1リクエスト）
起票前に `+"`POST %s/api/articles/check-duplicates`"+` を呼び、類似記事の有無を確認する。
`+"```powershell"+`
$body = @{ subject = "記事タイトル"; description = "本文概要"; limit = 5 } | ConvertTo-Json -Compress
Invoke-RestMethod -Method Post "%s/api/articles/check-duplicates" -ContentType "application/json; charset=utf-8" -Body ([Text.Encoding]::UTF8.GetBytes($body)) -UseDefaultCredentials
`+"```"+`
- 既存記事と強く重複する場合は `+"`PUT %s/api/articles/{id}`"+` での追記・更新を提案する。別切り口なら新規作成を続行する。

### Step 2: ユーザー承認後に起票または更新
- 新規起票: `+"`POST %s/api/articles`"+`（`+"`subject`, `description`, `kbType` (`手順書`|`業務メモ`|`困りごと`|`まとめ`), `isRoutine`"+`）
- 既存更新: `+"`PUT %s/api/articles/{id}`"+`（`+"`subject`, `description`, `notes`"+`）
- 完了後、作成・更新された記事 URL（`+"`%s/?article={id}`"+`）を報告する。
`,
		projSummary,
		cfg.CreateRouting.RoutineProcedureProject,
		cfg.CreateRouting.DefaultProject,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
		baseURL,
	)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	addFile := func(name, content string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(content))
		return err
	}

	if err := addFile("kb-search/SKILL.md", searchSkill); err != nil {
		return nil, err
	}
	if err := addFile("kb-submit/SKILL.md", submitSkill); err != nil {
		return nil, err
	}
	mdTemplate := "## 結論・概要\n- 何を解決・説明する記事かを 1〜2 行で記載\n\n## 背景・判断理由（Why）\n- なぜこの手順・設定を採用しているのか\n\n## 手順（How）\n1. ステップ 1\n2. ステップ 2\n"
	textileTemplate := "h2. 結論・概要\n\n* 何を解決・説明する記事かを 1〜2 行で記載\n\nh2. 背景・判断理由（Why）\n\n* なぜこの手順・設定を採用しているのか\n\nh2. 手順（How）\n\n# ステップ 1\n# ステップ 2\n"
	if err := addFile("kb-submit/references/template-markdown.md", mdTemplate); err != nil {
		return nil, err
	}
	if err := addFile("kb-submit/references/template-textile.md", textileTemplate); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
