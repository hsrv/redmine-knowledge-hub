package redmine

import (
	"context"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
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

func TestDashboardBadgeFixes(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Redmine.UserLoginMap = map[string]string{
		"sato": "佐藤 健太",
	}
	jst := time.FixedZone("Asia/Tokyo", 9*3600)
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, jst)

	articles := []model.Article{
		// Reaction arrives BEFORE 佐藤 健太's authored article: display name must still resolve to "佐藤 健太", not "sato".
		{
			ID:        10,
			Subject:   "Other",
			Author:    "田中 美咲",
			CreatedOn: now.Add(-20 * 24 * time.Hour),
			UpdatedOn: now.Add(-20 * 24 * time.Hour),
			Reactions: model.Reactions{
				HelpfulCount: 2,
				Daily:        map[string]string{"sato": "2026-12-21"},
				History:      map[string][]string{"sato": {"2026-12-20", "2026-12-21"}},
			},
		},
		// 佐藤 健太 also authored an archived article this week -> E badge must still count it (archived doesn't erase badge credit)
		// AND both E and G level-ups must appear in RecentLevelUps!
		{
			ID:        11,
			Subject:   "Old Note",
			Author:    "佐藤 健太",
			Archived:  true,
			CreatedOn: now.Add(-2 * 24 * time.Hour),
			UpdatedOn: now.Add(-2 * 24 * time.Hour),
		},
	}

	dash := ComputeDashboard(cfg, articles, "sato", now, nil, false)

	// Verify multi-day History counted 2 for G (Team Supporter) and archived article counted 1 for E (Knowledge Builder).
	var gotE, gotG int
	for _, b := range dash.MyBadges {
		if b.Code == "E" {
			gotE = b.Count
		}
		if b.Code == "G" {
			gotG = b.Count
		}
	}
	if gotE != 1 {
		t.Fatalf("expected archived article to keep E count=1, got %d", gotE)
	}
	if gotG != 2 {
		t.Fatalf("expected 2-day reaction history to give G count=2, got %d", gotG)
	}

	// Verify both E and G level-ups appear for "佐藤 健太" (canonical display name, not "sato").
	var sawE, sawG bool
	for _, lu := range dash.RecentLevelUps {
		if lu.Author == "sato" {
			t.Fatalf("expected canonical display name '佐藤 健太', got raw login 'sato': %+v", lu)
		}
		if lu.Author == "佐藤 健太" && lu.Code == "E" {
			sawE = true
		}
		if lu.Author == "佐藤 健太" && lu.Code == "G" {
			sawG = true
		}
	}
	if !sawE || !sawG {
		t.Fatalf("expected both E and G level-ups for 佐藤 健太, got %+v", dash.RecentLevelUps)
	}
}

func TestDashboardDocMaintainerAndLibraryArchitectFixes(t *testing.T) {
	cfg := config.DefaultConfig()
	jst := time.FixedZone("Asia/Tokyo", 9*3600)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, jst)
	prevSeason := time.Date(2026, 7, 10, 12, 0, 0, 0, jst) // 2026-H1

	articles := []model.Article{
		// #100: Created in previous season by 佐藤 健太, updated 2 days ago by 田中 美咲 via journal.
		// Doc Maintainer (R) must credit 田中 美咲 (actual maintainer), NOT 佐藤 健太 on that same day.
		{
			ID:        100,
			Subject:   "運用手順書",
			KBType:    model.TypeProcedure,
			Author:    "佐藤 健太",
			CreatedOn: prevSeason,
			UpdatedOn: now.Add(-2 * 24 * time.Hour),
			Journals: []model.Journal{
				{ID: 1, Author: "田中 美咲", Notes: "手順を最新化しました", CreatedOn: now.Add(-2 * 24 * time.Hour)},
			},
		},
		// #200: Summary created in previous season by 鈴木 大輔, with a brand-new child #201 added 1 day ago
		// and duplicate ID 201 in ManualSummaryIDs.
		// Library Architect (C) must count +1 in current season (and NOT double-count 201).
		{
			ID:               200,
			Subject:          "リリースまとめ",
			KBType:           model.TypeSummary,
			IsSummary:        true,
			Author:           "鈴木 大輔",
			CreatedOn:        prevSeason,
			UpdatedOn:        now.Add(-1 * 24 * time.Hour),
			ChildIDs:         []int{201},
			ManualSummaryIDs: []int{201},
		},
		{
			ID:        201,
			Subject:   "新しい手順",
			KBType:    model.TypeProcedure,
			Author:    "山田 太郎",
			ParentID:  200,
			CreatedOn: now.Add(-1 * 24 * time.Hour),
			UpdatedOn: now.Add(-1 * 24 * time.Hour),
		},
	}

	// Check 田中 美咲 got R=1 this season and leveled up in RecentLevelUps.
	dashTanaka := ComputeDashboard(cfg, articles, "田中 美咲", now, nil, false)
	var tanakaR int
	for _, b := range dashTanaka.MyBadges {
		if b.Code == "R" {
			tanakaR = b.Count
		}
	}
	if tanakaR != 1 {
		t.Fatalf("expected 田中 美咲 to get R=1 from maintenance journal, got %d", tanakaR)
	}

	// Check 鈴木 大輔 got C=1 in current season (from child #201 added 1 day ago, deduplicated) and leveled up.
	dashSuzuki := ComputeDashboard(cfg, articles, "鈴木 大輔", now, nil, false)
	var suzukiC int
	for _, b := range dashSuzuki.MyBadges {
		if b.Code == "C" {
			suzukiC = b.Count
		}
	}
	if suzukiC != 1 {
		t.Fatalf("expected 鈴木 大輔 to get C=1 in current season for new child #201 (deduped), got %d", suzukiC)
	}
	var sawTanakaR, sawSuzukiC bool
	for _, lu := range dashSuzuki.RecentLevelUps {
		if lu.Author == "田中 美咲" && lu.Code == "R" {
			sawTanakaR = true
		}
		if lu.Author == "鈴木 大輔" && lu.Code == "C" {
			sawSuzukiC = true
		}
	}
	if !sawTanakaR || !sawSuzukiC {
		t.Fatalf("expected both 田中 美咲(R) and 鈴木 大輔(C) in RecentLevelUps, got %+v", dashSuzuki.RecentLevelUps)
	}
}

func TestComputeSpotlightMostViewedPureRanking(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	articles := []model.Article{
		{
			ID:           1,
			Subject:      "一番人気＆最多閲覧の記事",
			CreatedOn:    now.Add(-20 * 24 * time.Hour),
			UpdatedOn:    now.Add(-1 * 24 * time.Hour),
			HelpfulCount: 10,
			ViewCount:    500,
			Reactions:    model.Reactions{HelpfulCount: 10, Daily: map[string]string{"sato": "2026-12-21"}},
		},
		{
			ID:        2,
			Subject:   "2番目の閲覧記事",
			CreatedOn: now.Add(-30 * 24 * time.Hour),
			UpdatedOn: now.Add(-30 * 24 * time.Hour),
			ViewCount: 120,
		},
	}

	sp := ComputeSpotlight(articles, now)
	if len(sp.RecentlyUsed) == 0 || sp.RecentlyUsed[0].ID != 1 {
		t.Fatalf("expected #1 in RecentlyUsed, got %+v", sp.RecentlyUsed)
	}
	if len(sp.MostViewed) == 0 || sp.MostViewed[0].ID != 1 {
		t.Fatalf("expected #1 (500 PV) to be #1 in MostViewed without cross-tab exclusion, got %+v", sp.MostViewed)
	}
}

func TestDashboardStatsSinceExcludesPreLaunchTests(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.StatsSince = "2026-12-15"
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	articles := []model.Article{
		// Pre-launch test article (before 2026-12-15) -> excluded from badges & monthly activity
		{ID: 1, Subject: "テスト記事", Author: "佐藤 健太", CreatedOn: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC), UpdatedOn: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)},
		// Post-launch article (after 2026-12-15) -> included
		{ID: 2, Subject: "本番記事", Author: "佐藤 健太", CreatedOn: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), UpdatedOn: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)},
	}

	dash := ComputeDashboard(cfg, articles, "佐藤 健太", now, nil, false)
	if dash.StatsSince != "2026-12-15" {
		t.Fatalf("expected StatsSince=2026-12-15, got %q", dash.StatsSince)
	}
	if len(dash.MonthlyTrends) != 1 || dash.MonthlyTrends[0].Month != "2026-12" || dash.MonthlyTrends[0].Activities != 1 {
		t.Fatalf("expected only 2026-12 with 1 post-launch activity, got %+v", dash.MonthlyTrends)
	}
	for _, b := range dash.MyBadges {
		if b.Code == "E" && b.Count != 1 {
			t.Fatalf("expected E badge count=1 (pre-launch test excluded), got %d", b.Count)
		}
	}
}
