package server

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

// BuildAgentSkillBundleZip generates a ready-to-use ZIP containing team Agent Skills
// (kb-search and kb-submit) powered by fast, low-token REST APIs (no MCP required).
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
		role := "ナレッジ（手順書・業務メモ・困りごと・まとめ）"
		if p.IsRoutine {
			role = "定型業務手順書"
		}
		projLines = append(projLines, fmt.Sprintf("- `%s`（%s）: %s", p.ID, p.Label, role))
	}
	projSummary := strings.Join(projLines, "\n")

	fmtMode := cfg.Redmine.NormalizedTextFormatting() // "textile" or "markdown"
	var formatGuide, templatePath, templateBody string
	if fmtMode == "textile" {
		formatGuide = "このナレッジベースは **Redmine Textile 記法** を使用しています。**必ず Textile 記法で作成してください（Markdown の `##` や ```` ``` ```` は使わないこと）。**\n- 見出し: `h2. 見出し`, `h3. 小見出し`\n- 箇条書き: `* 項目` / 番号付き: `# 手順`\n- コードブロック: `<pre><code class=\"powershell\">...</code></pre>` / インラインコード: `@code@`\n- リンク: `\"リンク文字\":https://...` / 太字: `*太字*`"
		templatePath = "kb-submit/references/template-textile.md"
		templateBody = "h2. 概要\n\n* 何についての記事かを簡潔に記載\n\nh2. 手順・内容\n\n# ステップ 1\n# ステップ 2\n\nh2. 補足・関連リンク\n\n* 必要に応じて記載\n"
	} else {
		formatGuide = "このナレッジベースは **Markdown 記法** を使用しています。**必ず Markdown 記法で作成してください。**\n- 見出し: `## 見出し`, `### 小見出し`\n- 箇条書き: `- 項目` / 番号付き: `1. 手順`\n- コードブロック: ```` ```powershell ```` / インラインコード: `` `code` ``"
		templatePath = "kb-submit/references/template-markdown.md"
		templateBody = "## 概要\n- 何についての記事かを簡潔に記載\n\n## 手順・内容\n1. ステップ 1\n2. ステップ 2\n\n## 補足・関連リンク\n- 必要に応じて記載\n"
	}

	searchSkill := fmt.Sprintf(`---
name: kb-search
description: >-
  Search internal knowledge across %s via low-token REST API (no MCP required).
---

# 社内ナレッジ検索 Skill（kb-search）

社内ナレッジハブ（%s）から該当記事を素早く探します（MCP 不要）。

## 手順（低トークン・最小リクエスト）
1. まず `+"`GET %s/api/search?q=<URLエンコード済み語句>&limit=8`"+` で検索する。
   `+"```powershell"+`
   Invoke-RestMethod "%s/api/search?q=<query>&limit=8" -UseDefaultCredentials
   `+"```"+`
2. ヒットしない・言い換えや曖昧な質問のときは、`+"`GET %s/api/index?compact=1`"+`（タイトル・ID・URL のみの超軽量一覧）を取得し、意味的に近い記事を選ぶ。
   ※ それでも見つからない場合のみ、ユーザーに確認してから `+"`GET %s/api/board`"+` を取得する。
3. **回答は該当記事の「タイトル」と「リンク（`+"`%s/?article={id}`"+`）」のみ箇条書きで簡潔に返す。**
   ※ 本文取得（`+"`GET %s/api/articles/{id}`"+`）はトークン節約のため原則行わず、ユーザーから「中身を要約して」「手順を教えて」と明示的に求められた場合のみ実行する。
`,
		cfg.Server.DisplayTitle(),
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
  with duplicate check using the hub's configured text format (%s).
---

# ナレッジ投稿・更新 Skill（kb-submit）

作業ログや会話内容から記事を下書きし、重複確認のうえ REST API で起票・更新します（MCP 不要）。

## 必須：本文の記法（%s）
%s
テンプレート参照: `+"`%s`"+`

## 対象プロジェクト（サーバー側自動振り分け）
%s
- 定型業務の手順書のみ `+"`%s`"+`（`+"`isRoutine: true, kbType: \"手順書\"`"+`）、それ以外は `+"`%s`"+` へ自動振り分け。

## ワークフロー
1. ユーザーのメモ・会話内容を上記 **%s 記法** で自然に整理して下書きする（不要な項目は省いて簡潔にまとめる）。
2. `+"`POST %s/api/articles/check-duplicates`"+`（`+"`subject`, `description`, `limit: 5`"+`）で重複候補を確認する。
   - 強く重複する記事があれば `+"`PUT %s/api/articles/{id}`"+` での更新を提案する。
3. ユーザー承認後、新規は `+"`POST %s/api/articles`"+`、更新は `+"`PUT %s/api/articles/{id}`"+` を実行し、記事リンク（`+"`%s/?article={id}`"+`）を返す。
`,
		fmtMode,
		fmtMode,
		formatGuide,
		templatePath,
		projSummary,
		cfg.CreateRouting.RoutineProcedureProject,
		cfg.CreateRouting.DefaultProject,
		fmtMode,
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
	if err := addFile(templatePath, templateBody); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
