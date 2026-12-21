package redmine

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

// DemoStore provides a realistic in-memory multi-project dataset for -demo mode and tests.
type DemoStore struct {
	mu          sync.RWMutex
	cfg         *config.Config
	issues      []RawIssueWithProject
	attachments map[int]*AttachmentData
	nextID      int
}

func NewDemoStore(cfg *config.Config) *DemoStore {
	now := time.Now().UTC()
	daysAgo := func(d int) string {
		return now.Add(-time.Duration(d) * 24 * time.Hour).Format(time.RFC3339)
	}
	dayStr := func(d int) string {
		return now.Add(-time.Duration(d) * 24 * time.Hour).Format("2006-01-02")
	}
	reactJSON := func(count int, daily map[string]string) string {
		b, _ := json.Marshal(model.Reactions{HelpfulCount: count, Daily: daily})
		return string(b)
	}

	samplePDF := BuildSampleSlidePDF("v2.0 Release & Coverity Guide", []string{
		"1. Pre-flight Checklist\n- Verify build artifacts in shared folder\n- Run Coverity static analysis scan\n- Confirm zero High-impact defects",
		"2. Package Signing & DL Site\n- Request digital signature via release pipeline\n- Upload verified installer to staging\n- Update release notes in Redmine #1001",
		"3. Post-release Verification\n- Run smoke test on clean Windows VM\n- Notify team channel in Microsoft Teams\n- Mark checklist completed",
	})

	sampleExcel := []byte("Step,Owner,Check\n1,Dev,Build OK\n2,QA,Coverity OK\n")

	attachments := map[int]*AttachmentData{
		9001: {
			Filename:    "v2_0_Release_Overview.pdf",
			ContentType: "application/pdf",
			Data:        samplePDF,
		},
		9002: {
			Filename:    "v2_0_Checklist.xlsx",
			ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			Data:        sampleExcel,
		},
	}

	cf := func(kbType, emoji, tags, reactions, stale, summaryIDs, anon string) []RawCustomField {
		return []RawCustomField{
			{ID: 1, Name: "kb_type", Value: kbType},
			{ID: 2, Name: "kb_emoji", Value: emoji},
			{ID: 3, Name: "kb_tags", Value: tags},
			{ID: 4, Name: "kb_reactions_json", Value: reactions},
			{ID: 5, Name: "kb_stale_flag", Value: stale},
			{ID: 6, Name: "kb_summary_ids", Value: summaryIDs},
			{ID: 7, Name: "kb_anonymous", Value: anon},
		}
	}

	issues := []RawIssueWithProject{
		// --- team_routine (定型業務) ---
		{
			ProjectID: "team_routine",
			Issue: RawIssue{
				ID:          1001,
				Project:     IDName{ID: 1, Name: "定型業務"},
				Tracker:     IDName{ID: 1, Name: "まとめ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 10, Name: "佐藤 健太"},
				AssignedTo:  &IDName{ID: 10, Name: "佐藤 健太"},
				Subject:     "v2.0 リリース定型作業まとめ",
				Description: "{{toc}}\n\n## 概要\nv2.0 フェーズにおける標準リリース手順の親チケットです。各子チケットの順に作業を実施してください。\n\n関連ドキュメント格納先：\n`\\\\fileserver.example.local\\shared\\project\\release\\v2.0 資料 (確定版)`\n\n## 事前確認\n{{collapse(事前確認チェックリストを開く, チェックリストを閉じる)\n- ビルド番号が確定していること\n- Coverity 静的解析（#1002）で重大指摘が 0 件であること\n- DL サイト更新手順（#1003）の承認者が確定していること\n}}\n\n旧ナレッジ参照：{{article(42)}}",
				CustomFields: cf(
					model.TypeProcedure, "🚀", "リリース,Coverity",
					reactJSON(6, map[string]string{"sato": dayStr(1), "tanaka": dayStr(2), "suzuki": dayStr(4), "watanabe": dayStr(9)}),
					"", "", "0",
				),
				Attachments: []RawAttachment{
					{ID: 9001, Filename: "v2_0_Release_Overview.pdf", Filesize: int64(len(samplePDF)), ContentType: "application/pdf", Author: IDName{ID: 10, Name: "佐藤 健太"}, CreatedOn: daysAgo(5)},
					{ID: 9002, Filename: "v2_0_Checklist.xlsx", Filesize: int64(len(sampleExcel)), ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", Author: IDName{ID: 10, Name: "佐藤 健太"}, CreatedOn: daysAgo(5)},
				},
				Journals: []RawJournal{
					{ID: 1, User: IDName{ID: 11, Name: "田中 美咲"}, Notes: "2026年Q4版に合わせてチェックリストを更新しました。", CreatedOn: daysAgo(3)},
				},
				CreatedOn:   daysAgo(90),
				UpdatedOn:   daysAgo(2),
				LockVersion: 3,
			},
		},
		{
			ProjectID: "team_routine",
			Issue: RawIssue{
				ID:          1002,
				Project:     IDName{ID: 1, Name: "定型業務"},
				Tracker:     IDName{ID: 1, Name: "ナレッジ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 10, Name: "佐藤 健太"},
				Parent:      &RawParent{ID: 1001},
				Subject:     "Coverity 静的解析の実行とトリアージ手順",
				Description: "{{toc}}\n\n## 1. 解析コマンド実行\nビルドサーバー上で以下を実行します。\n\n```powershell\ncov-build --dir cov-int msbuild SampleApp.sln /p:Configuration=Release\ncov-analyze --dir cov-int --all\ncov-commit-defects --dir cov-int --stream sampleapp-main\n```\n\n## 2. 指摘の確認基準\nHigh / Medium の新規指摘は必ずコメントに判断理由（Why）を残してください。\n親手順：#1001\n\nログ退避先：\\\\fileserver.example.local\\shared\\project\\logs\\coverity",
				CustomFields: cf(
					model.TypeProcedure, "🛡️", "Coverity,静的解析",
					reactJSON(4, map[string]string{"tanaka": dayStr(2), "yamada": dayStr(3), "suzuki": dayStr(8)}),
					"", "", "0",
				),
				CreatedOn:   daysAgo(85),
				UpdatedOn:   daysAgo(4),
				LockVersion: 2,
				Relations: []RawRelation{
					{ID: 1, IssueID: 1002, IssueToID: 2005, RelationType: "relates"},
				},
			},
		},
		{
			ProjectID: "team_routine",
			Issue: RawIssue{
				ID:          1003,
				Project:     IDName{ID: 1, Name: "定型業務"},
				Tracker:     IDName{ID: 1, Name: "ナレッジ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 11, Name: "田中 美咲"},
				Parent:      &RawParent{ID: 1001},
				Subject:     "DLサイト更新・ライセンス発行申請手順",
				Description: "## 概要\n製品リリース時のダウンロードサイト掲載およびライセンス発行の定型手順です。\n\n## 手順\n1. 署名済みインストーラを \\\\fileserver.example.local\\shared\\project\\staging\\dl_upload へ配置\n2. 翻訳依頼（#2002）が完了していることを確認\n3. 公開申請フォームを提出\n\n## 注意事項\nファイル名に全角文字を含めないこと。",
				CustomFields: cf(
					model.TypeProcedure, "📦", "リリース,DLサイト,ライセンス",
					reactJSON(3, map[string]string{"sato": dayStr(5), "watanabe": dayStr(10)}),
					"", "", "0",
				),
				CreatedOn:   daysAgo(80),
				UpdatedOn:   daysAgo(10),
				LockVersion: 1,
			},
		},
		{
			ProjectID: "team_routine",
			Issue: RawIssue{
				ID:          1004,
				Project:     IDName{ID: 1, Name: "定型業務"},
				Tracker:     IDName{ID: 1, Name: "ナレッジ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 12, Name: "鈴木 大輔"},
				AssignedTo:  &IDName{ID: 12, Name: "鈴木 大輔"},
				Subject:     "旧SampleApp ビルド環境構築手順（2024年版）",
				Description: "h2. 旧環境構築手順\n\nVisual Studio 2019 を利用した旧 SampleApp ビルド手順です。\n現在は VS2022 へ移行中のため、最新情報は確認が必要です。\n\n資材パス：\\\\fileserver.example.local\\shared\\project\\legacy\\sampleapp_2024",
				CustomFields: cf(
					model.TypeProcedure, "⚠️", "SampleApp,ビルド",
					reactJSON(0, map[string]string{}),
					`{"flagged":true,"reason":"VS2022へ移行済みのため手順の更新が必要","reportedAt":"2026-12-10","reportedBy":"田中 美咲"}`, "", "0",
				),
				CreatedOn:   daysAgo(430),
				UpdatedOn:   daysAgo(400),
				LockVersion: 1,
			},
		},

		// --- team_knowledge (ナレッジ) ---
		{
			ProjectID: "team_knowledge",
			Issue: RawIssue{
				ID:          2001,
				Project:     IDName{ID: 2, Name: "ナレッジ"},
				Tracker:     IDName{ID: 2, Name: "ナレッジ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 11, Name: "田中 美咲"},
				Subject:     "ローカル開発環境（Go + Vite + Windows）セットアップ手順",
				Description: "{{toc}}\n\n## 背景（Why）\n社内プロキシ環境下で npm / go コマンドの証明書エラーが出やすいため、初日につまずかないための非定型手順書をまとめました。\n\n## 1. Go と Node.js の導入\n- Go 1.24 以上\n- Node.js 22 LTS 以上\n\n## 2. PowerShell 実行ポリシー回避\n社内端末では `npm.ps1` がブロックされる場合があるため `npm.cmd` を使用します。\n\n```powershell\nnpm.cmd install\nnpm.cmd run build\n```\n\n## 3. 関連リンク\n定型リリース手順は #1001 を参照してください。",
				CustomFields: cf(
					model.TypeProcedure, "🛠️", "環境構築,Windows,Go",
					reactJSON(5, map[string]string{"yamada": dayStr(1), "watanabe": dayStr(2), "sato": dayStr(6)}),
					"", "", "0",
				),
				CreatedOn:   daysAgo(20),
				UpdatedOn:   daysAgo(1),
				LockVersion: 2,
			},
		},
		{
			ProjectID: "team_knowledge",
			Issue: RawIssue{
				ID:          2002,
				Project:     IDName{ID: 2, Name: "ナレッジ"},
				Tracker:     IDName{ID: 2, Name: "ナレッジ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 13, Name: "山田 太郎"},
				Subject:     "多言語リソース翻訳依頼のコツとよくある差し戻し事例",
				Description: "## 要点\n翻訳ベンダーへの依頼時、UI 文脈（画面キャプチャや文字数制限）を添えないと誤訳・レイアウト崩れが頻発します。\n\n## 判断基準（Why）\n- ボタンラベルは英語比 1.3 倍の余白を確保\n- 変数プレースホルダ（`{0}` 等）の意味をコメント列に明記\n\n参考テンプレート：\\\\fileserver.example.local\\shared\\project\\l10n\\templates\n\nDLサイト更新手順（#1003）の前に完了しておく必要があります。",
				CustomFields: cf(
					model.TypeMemo, "🌐", "翻訳,リリース,UI",
					reactJSON(3, map[string]string{"tanaka": dayStr(3), "suzuki": dayStr(5)}),
					"", "", "0",
				),
				CreatedOn:   daysAgo(15),
				UpdatedOn:   daysAgo(5),
				LockVersion: 1,
			},
		},
		{
			ProjectID: "team_knowledge",
			Issue: RawIssue{
				ID:          2003,
				Project:     IDName{ID: 2, Name: "まとめ"},
				Tracker:     IDName{ID: 3, Name: "まとめ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 11, Name: "田中 美咲"},
				Subject:     "新メンバー向け オンボーディング完全ガイド（最初の1週間）",
				Description: "## ようこそ！\nチーム配属後、最初の 1 週間で読むべき記事をプロジェクト横断でまとめました。\n\n1. ローカル開発環境を整える（#2001）\n2. 翻訳・UI 運用の背景を知る（#2002）\n3. 定型リリースの全体像を把握する（#1001）",
				CustomFields: cf(
					model.TypeSummary, "🌱", "環境構築",
					reactJSON(5, map[string]string{"watanabe": dayStr(1), "yamada": dayStr(4), "sato": dayStr(12)}),
					"", "2001,2002,1001", "0",
				),
				CreatedOn:   daysAgo(30),
				UpdatedOn:   daysAgo(3),
				LockVersion: 2,
			},
		},
		{
			ProjectID: "team_knowledge",
			Issue: RawIssue{
				ID:          2004,
				Project:     IDName{ID: 2, Name: "ナレッジ"},
				Tracker:     IDName{ID: 2, Name: "ナレッジ"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 12, Name: "鈴木 大輔"},
				Subject:     "IIS ARR 経由での添付ファイル 404 障害と再発防止",
				Description: "## 発生事象\n日本語ファイル名を含む添付ファイルをダウンロードした際、IIS URL Rewrite のダブルエスケープ設定により 404 が発生した。\n\n## 根本原因（Why）\n`requestFiltering` の `allowDoubleEscaping` および UTF-8 パスエンコード仕様の考慮漏れ。\n\n## 再発防止策\n- 添付プロキシ URL は `/api/attachments/{id}/{filename}` とし、バックエンドでは ID ベースで解決する\n- ステージング環境での日本語ファイル名スモークテストを定型化（#1001）",
				CustomFields: cf(
					model.TypeMemo, "🔍", "IIS,障害対応,Windows",
					reactJSON(5, map[string]string{"sato": dayStr(2), "tanaka": dayStr(5), "yamada": dayStr(9)}),
					"", "", "0",
				),
				CreatedOn:   daysAgo(12),
				UpdatedOn:   daysAgo(6),
				LockVersion: 1,
			},
		},
		{
			ProjectID: "team_knowledge",
			Issue: RawIssue{
				ID:          2005,
				Project:     IDName{ID: 2, Name: "困りごと"},
				Tracker:     IDName{ID: 4, Name: "困りごと"},
				Status:      IDName{ID: 3, Name: "解決済み"},
				Author:      IDName{ID: 14, Name: "渡辺 翔"},
				Subject:     "SampleApp デバッグビルド時にリンクエラー LNK1104 が出る",
				Description: "VS2022 に移行してから、SampleApp プロジェクトのデバッグビルド時に `LNK1104: cannot open file 'libapp.lib'` が発生します。\n環境変数の設定漏れでしょうか？",
				CustomFields: cf(
					model.TypeSOS, "🆘", "SampleApp,ビルド,VS2022",
					reactJSON(3, map[string]string{"yamada": dayStr(3), "watanabe": dayStr(6)}),
					"", "", "0",
				),
				Journals: []RawJournal{
					{ID: 2, User: IDName{ID: 10, Name: "佐藤 健太"}, Notes: "x64 構成の依存プロジェクト `app-core` を先に一度ビルドすると解消します！VS2022 でソリューションのビルド順序がリセットされる既知現象です。", CreatedOn: daysAgo(7)},
					{ID: 3, User: IDName{ID: 14, Name: "渡辺 翔"}, Notes: "解消しました！ありがとうございます！これは手順書に追記しておくと良さそうですね。", CreatedOn: daysAgo(6)},
				},
				CreatedOn:   daysAgo(8),
				UpdatedOn:   daysAgo(6),
				LockVersion: 2,
			},
		},
		{
			ProjectID: "team_knowledge",
			Issue: RawIssue{
				ID:          2007,
				Project:     IDName{ID: 2, Name: "困りごと"},
				Tracker:     IDName{ID: 4, Name: "困りごと"},
				Status:      IDName{ID: 1, Name: "公開中"},
				Author:      IDName{ID: 14, Name: "渡辺 翔"},
				Subject:     "コードレビューの粒度や承認目安はどこに書かれていますか？",
				Description: "チーム内の PR レビューで「どこまで指摘すべきか」「LGTM を出してよい基準」がわからず少し迷っています。\n暗黙のルールがあればナレッジ化してもらえると嬉しいです。",
				CustomFields: cf(
					model.TypeSOS, "💬", "",
					reactJSON(1, map[string]string{"tanaka": dayStr(1)}),
					"", "", "0",
				),
				Journals: []RawJournal{
					{ID: 4, User: IDName{ID: 11, Name: "田中 美咲"}, Notes: "良い質問ありがとうございます！来週のふりかえりで明文化してオンボーディング（#2003）に追加しましょう。", CreatedOn: daysAgo(1)},
				},
				CreatedOn:   daysAgo(2),
				UpdatedOn:   daysAgo(1),
				LockVersion: 1,
			},
		},
		{
			ProjectID: "team_knowledge",
			Issue: RawIssue{
				ID:          2008,
				Project:     IDName{ID: 2, Name: "ナレッジ"},
				Tracker:     IDName{ID: 2, Name: "ナレッジ"},
				Status:      IDName{ID: 9, Name: "アーカイブ"},
				Author:      IDName{ID: 12, Name: "鈴木 大輔"},
				Subject:     "【廃止】旧SVN リポジトリ運用ルール",
				Description: "Git 移行に伴い廃止済みです。履歴参照用としてアーカイブしています。",
				CustomFields: cf(
					model.TypeMemo, "🗄️", "SVN,廃止",
					reactJSON(0, map[string]string{}),
					"", "", "0",
				),
				CreatedOn:   daysAgo(700),
				UpdatedOn:   daysAgo(500),
				LockVersion: 1,
			},
		},
	}

	return &DemoStore{
		cfg:         cfg,
		issues:      issues,
		attachments: attachments,
		nextID:      3000,
	}
}

func buildSampleSkillZip() []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("coverity-triage/SKILL.md")
	_, _ = w.Write([]byte(`---
name: coverity-triage
description: Draft Coverity triage justifications based on team standards.
---
# Coverity Triage Skill
1. Inspect the defect category and code snippet.
2. Reference team rule #1002 and draft a clear Why justification.
`))
	_ = zw.Close()
	return buf.Bytes()
}

func (d *DemoStore) IsDemo() bool     { return true }
func (d *DemoStore) InvalidateCache() {}

func (d *DemoStore) ListRawIssues(_ context.Context) ([]RawIssueWithProject, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]RawIssueWithProject, len(d.issues))
	copy(out, d.issues)
	return out, nil
}

func (d *DemoStore) GetRawIssue(_ context.Context, id int) (RawIssueWithProject, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, it := range d.issues {
		if it.Issue.ID == id {
			return it, nil
		}
	}
	return RawIssueWithProject{}, fmt.Errorf("article #%d not found", id)
}

func (d *DemoStore) ToggleHelpful(_ context.Context, id int, user string, today string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.issues {
		if d.issues[i].Issue.ID != id {
			continue
		}
		raw := getCFString(d.issues[i].Issue.CustomFields, d.cfg.Mapping.CustomFields.KBReactionsJSONID, d.cfg.Mapping.CustomFields.KBReactionsName)
		reac := ParseReactionsJSON(raw)
		added := toggleDailyHelpful(&reac, user, today)
		encoded, _ := json.Marshal(reac)
		setCFString(&d.issues[i].Issue.CustomFields, d.cfg.Mapping.CustomFields.KBReactionsJSONID, d.cfg.Mapping.CustomFields.KBReactionsName, string(encoded))
		d.issues[i].Issue.LockVersion++
		return added, nil
	}
	return false, fmt.Errorf("article #%d not found", id)
}

func (d *DemoStore) AddComment(_ context.Context, id int, notes string, resolveSOS bool, user string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.issues {
		if d.issues[i].Issue.ID != id {
			continue
		}
		d.issues[i].Issue.Journals = append(d.issues[i].Issue.Journals, RawJournal{
			ID:        len(d.issues[i].Issue.Journals) + 100,
			User:      IDName{ID: 1, Name: user},
			Notes:     strings.TrimSpace(notes),
			CreatedOn: time.Now().UTC().Format(time.RFC3339),
		})
		if resolveSOS {
			d.issues[i].Issue.Status = IDName{ID: 3, Name: "解決済み"}
		}
		d.issues[i].Issue.UpdatedOn = time.Now().UTC().Format(time.RFC3339)
		d.issues[i].Issue.LockVersion++
		return nil
	}
	return fmt.Errorf("article #%d not found", id)
}

func (d *DemoStore) SetArchived(_ context.Context, id int, archived bool, _ string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.issues {
		if d.issues[i].Issue.ID != id {
			continue
		}
		if archived {
			d.issues[i].Issue.Status = IDName{ID: 9, Name: "アーカイブ"}
		} else {
			d.issues[i].Issue.Status = IDName{ID: 1, Name: "公開中"}
		}
		d.issues[i].Issue.UpdatedOn = time.Now().UTC().Format(time.RFC3339)
		d.issues[i].Issue.LockVersion++
		return nil
	}
	return fmt.Errorf("article #%d not found", id)
}

func (d *DemoStore) CreateArticle(_ context.Context, req CreateArticleRequest) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	proj, err := d.cfg.ResolveCreateProject(req.KBType, req.IsRoutine)
	if err != nil {
		return 0, err
	}
	id := d.nextID
	d.nextID++

	now := time.Now().UTC().Format(time.RFC3339)
	authorName := strings.TrimSpace(req.AuthorDisplay)
	if authorName == "" || req.IsAnonymous {
		authorName = "system-bot"
	}
	anonVal := "0"
	if req.IsAnonymous {
		anonVal = "1"
	}
	status := IDName{ID: 1, Name: "公開中"}
	if req.ForceDraftStatus {
		status = IDName{ID: 2, Name: "下書き"}
	}
	var parent *RawParent
	if req.ParentID > 0 {
		parent = &RawParent{ID: req.ParentID}
	}
	summaryStrs := make([]string, 0, len(req.SummaryIDs))
	for _, sid := range req.SummaryIDs {
		if sid > 0 {
			summaryStrs = append(summaryStrs, fmt.Sprintf("%d", sid))
		}
	}

	issue := RawIssue{
		ID:          id,
		Project:     IDName{ID: 2, Name: proj.Label},
		Tracker:     IDName{ID: 2, Name: req.KBType},
		Status:      status,
		Author:      IDName{ID: 99, Name: authorName},
		Subject:     strings.TrimSpace(req.Subject),
		Description: req.Description,
		Parent:      parent,
		CustomFields: []RawCustomField{
			{ID: 1, Name: d.cfg.Mapping.CustomFields.KBTypeName, Value: req.KBType},
			{ID: 2, Name: d.cfg.Mapping.CustomFields.KBEmojiName, Value: req.Emoji},
			{ID: 3, Name: d.cfg.Mapping.CustomFields.KBTagsName, Value: strings.Join(req.Tags, ",")},
			{ID: 4, Name: d.cfg.Mapping.CustomFields.KBReactionsName, Value: `{"used":[],"thanks":[]}`},
			{ID: 5, Name: d.cfg.Mapping.CustomFields.KBStaleFlagName, Value: ""},
			{ID: 6, Name: d.cfg.Mapping.CustomFields.KBSummaryIDsName, Value: strings.Join(summaryStrs, ",")},
			{ID: 7, Name: d.cfg.Mapping.CustomFields.KBAnonymousName, Value: anonVal},
		},
		CreatedOn:   now,
		UpdatedOn:   now,
		LockVersion: 1,
	}
	d.issues = append(d.issues, RawIssueWithProject{ProjectID: proj.ID, Issue: issue})
	return id, nil
}

func (d *DemoStore) UpdateArticle(_ context.Context, id int, req UpdateArticleRequest, user string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.issues {
		if d.issues[i].Issue.ID != id {
			continue
		}
		if req.Subject != nil && strings.TrimSpace(*req.Subject) != "" {
			d.issues[i].Issue.Subject = strings.TrimSpace(*req.Subject)
		}
		if req.Description != nil {
			d.issues[i].Issue.Description = *req.Description
		}
		if req.KBType != nil && strings.TrimSpace(*req.KBType) != "" {
			setCFString(&d.issues[i].Issue.CustomFields, d.cfg.Mapping.CustomFields.KBTypeID, d.cfg.Mapping.CustomFields.KBTypeName, *req.KBType)
		}
		if req.Emoji != nil {
			setCFString(&d.issues[i].Issue.CustomFields, d.cfg.Mapping.CustomFields.KBEmojiID, d.cfg.Mapping.CustomFields.KBEmojiName, *req.Emoji)
		}
		if req.HasTags {
			setCFString(&d.issues[i].Issue.CustomFields, d.cfg.Mapping.CustomFields.KBTagsID, d.cfg.Mapping.CustomFields.KBTagsName, strings.Join(req.Tags, ","))
		}
		if strings.TrimSpace(req.Notes) != "" {
			d.issues[i].Issue.Journals = append(d.issues[i].Issue.Journals, RawJournal{
				ID:        len(d.issues[i].Issue.Journals) + 100,
				User:      IDName{ID: 1, Name: user},
				Notes:     req.Notes,
				CreatedOn: time.Now().UTC().Format(time.RFC3339),
			})
		}
		d.issues[i].Issue.UpdatedOn = time.Now().UTC().Format(time.RFC3339)
		d.issues[i].Issue.LockVersion++
		return nil
	}
	return fmt.Errorf("article #%d not found", id)
}

func (d *DemoStore) GetAttachment(_ context.Context, attachmentID int) (*AttachmentData, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	att, ok := d.attachments[attachmentID]
	if !ok {
		return nil, fmt.Errorf("attachment %d not found", attachmentID)
	}
	return att, nil
}

// toggleDailyHelpful increments helpfulCount once per (user, today); clicking again on the same day cancels it.
func toggleDailyHelpful(r *model.Reactions, user, today string) bool {
	k := strings.ToLower(strings.TrimSpace(user))
	if k == "" {
		k = "anonymous"
	}
	if r.Daily == nil {
		r.Daily = map[string]string{}
	}
	if r.Daily[k] == today {
		delete(r.Daily, k)
		if r.HelpfulCount > 0 {
			r.HelpfulCount--
		}
		return false
	}
	r.Daily[k] = today
	r.HelpfulCount++
	return true
}

func setCFString(fields *[]RawCustomField, id int, name, val string) {
	for i := range *fields {
		f := &(*fields)[i]
		if (id > 0 && f.ID == id) || (name != "" && strings.EqualFold(strings.TrimSpace(f.Name), strings.TrimSpace(name))) {
			f.Value = val
			return
		}
	}
	*fields = append(*fields, RawCustomField{ID: id, Name: name, Value: val})
}
