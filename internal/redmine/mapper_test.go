package redmine

import (
	"context"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

func TestBuildBoardDataAndSummaries(t *testing.T) {
	cfg := config.DefaultConfig()
	demo := NewDemoStore(cfg)
	raw, err := demo.ListRawIssues(context.Background())
	if err != nil {
		t.Fatalf("ListRawIssues failed: %v", err)
	}
	board := BuildBoardData(cfg, raw, "tanaka", true, time.Now().UTC())
	if len(board.Articles) == 0 {
		t.Fatalf("expected articles in board")
	}

	// Verify #1001 is detected as a parent-child summary with children 1002 and 1003.
	var found1001, found2003, found2007, found2008 bool
	for _, a := range board.Articles {
		switch a.ID {
		case 1001:
			found1001 = true
			if !a.IsSummary || len(a.ChildIDs) != 2 {
				t.Fatalf("expected #1001 to be summary with 2 children, got isSummary=%v children=%v", a.IsSummary, a.ChildIDs)
			}
			if a.ProjectBadge != "定型業務" {
				t.Fatalf("expected 定型業務 badge on #1001, got %q", a.ProjectBadge)
			}
		case 2003:
			found2003 = true
			if !a.IsSummary || len(a.ManualSummaryIDs) != 3 {
				t.Fatalf("expected #2003 manual summary with 3 items, got %v", a.ManualSummaryIDs)
			}
		case 2007:
			found2007 = true
			if a.Author != "渡辺 翔" {
				t.Fatalf("expected #2007 real-name author '渡辺 翔', got %q", a.Author)
			}
		case 2008:
			found2008 = true
			if !a.Archived {
				t.Fatalf("expected #2008 archived=true")
			}
		}
	}
	if !found1001 || !found2003 || !found2007 || !found2008 {
		t.Fatalf("missing expected demo articles")
	}

	// Verify BuildArticleDetail provides parent context prev/next for child #1002.
	raw1002, err := demo.GetRawIssue(context.Background(), 1002)
	if err != nil {
		t.Fatalf("GetRawIssue 1002 failed: %v", err)
	}
	detail := BuildArticleDetail(board, MapRawIssue(cfg, raw1002.ProjectID, raw1002.Issue, time.Now().UTC()))
	if len(detail.ParentContexts) == 0 {
		t.Fatalf("expected parent summary context for #1002")
	}
	if detail.ParentContexts[0].Next == nil || detail.ParentContexts[0].Next.ID != 1003 {
		t.Fatalf("expected next step #1003 for #1002, got %+v", detail.ParentContexts[0].Next)
	}

	// Verify standard built-in skill entry ("検索・投稿 Skills") appears in board.Skills.
	if len(board.Skills) != 1 || board.Skills[0].Name != "検索・投稿 Skills" {
		t.Fatalf("expected single built-in '検索・投稿 Skills' entry, got %+v", board.Skills)
	}
}

func TestDashboardWeeklyLevelUpAndUserAlias(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Redmine.UserLoginMap = map[string]string{
		"sato": "佐藤 健太",
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	raw := []RawIssueWithProject{
		// Alice already had 2 articles >7 days ago (Lv.1) and wrote 1 more 2 days ago (3 total, still Lv.1 -> NOT a level-up).
		{ProjectID: "team_knowledge", Issue: RawIssue{ID: 1, Subject: "A1", Author: IDName{Name: "Alice"}, Status: IDName{Name: "公開中"}, CreatedOn: now.Add(-20 * 24 * time.Hour).Format(time.RFC3339), UpdatedOn: now.Add(-20 * 24 * time.Hour).Format(time.RFC3339)}},
		{ProjectID: "team_knowledge", Issue: RawIssue{ID: 2, Subject: "A2", Author: IDName{Name: "Alice"}, Status: IDName{Name: "公開中"}, CreatedOn: now.Add(-15 * 24 * time.Hour).Format(time.RFC3339), UpdatedOn: now.Add(-15 * 24 * time.Hour).Format(time.RFC3339)}},
		{ProjectID: "team_knowledge", Issue: RawIssue{ID: 3, Subject: "A3", Author: IDName{Name: "Alice"}, Status: IDName{Name: "公開中"}, CreatedOn: now.Add(-2 * 24 * time.Hour).Format(time.RFC3339), UpdatedOn: now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)}},
		// 佐藤 健太 crossed Lv.0 -> Lv.1 (first article) 3 days ago -> genuine weekly level-up!
		{ProjectID: "team_knowledge", Issue: RawIssue{ID: 4, Subject: "S1", Author: IDName{Name: "佐藤 健太"}, Status: IDName{Name: "公開中"}, CreatedOn: now.Add(-3 * 24 * time.Hour).Format(time.RFC3339), UpdatedOn: now.Add(-3 * 24 * time.Hour).Format(time.RFC3339)}},
	}

	board := BuildBoardData(cfg, raw, `CORP\sato`, false, now)

	// Verify Fix 4: IIS login "CORP\sato" maps to "佐藤 健太" and gets E badge Lv.1 (count=1).
	if board.Dashboard.MyBadges[0].Count != 1 || board.Dashboard.MyBadges[0].Level != 1 {
		t.Fatalf("expected alias-matched MyBadges[0] Count=1 Level=1, got %+v", board.Dashboard.MyBadges[0])
	}

	// Verify Fix 3: Only 佐藤 健太 leveled up this week (Alice stayed at Lv.1 and must NOT appear).
	if len(board.Dashboard.RecentLevelUps) != 1 || board.Dashboard.RecentLevelUps[0].Author != "佐藤 健太" {
		t.Fatalf("expected only 佐藤 健太 in RecentLevelUps, got %+v", board.Dashboard.RecentLevelUps)
	}
}

func TestAutoEmojiForArticle(t *testing.T) {
	cases := []struct {
		subject string
		kbType  string
		want    string
	}{
		{"v2.0 リリース手順", "手順書", "🚀"},
		{"IIS ARR 経由での 404 障害対応", "業務メモ", "⚠️"},
		{"ローカル開発環境セットアップ", "手順書", "💻"},
		{"Coverity 静的解析手順", "手順書", "🔧"},
		{"困りごと相談", "困りごと", "🆘"},
		{"まとめガイド", "まとめ", "📚"},
	}
	for _, tc := range cases {
		if got := AutoEmojiForArticle(tc.subject, tc.kbType, false, false); got != tc.want {
			t.Errorf("AutoEmojiForArticle(%q, %q) = %q, want %q", tc.subject, tc.kbType, got, tc.want)
		}
	}
}
