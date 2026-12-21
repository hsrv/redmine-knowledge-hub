package redmine

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

func TestPropertyBadgeMonotonicityAndBounds(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for _, def := range badgeDefinitions {
		prevLv := 0
		for c := 0; c <= 500; c++ {
			b := buildInfiniteBadge(def, c)
			if b.Level < prevLv {
				t.Fatalf("badge %s not monotonic at count=%d: lv=%d < prev=%d", def.code, c, b.Level, prevLv)
			}
			if b.NextTarget <= b.PrevTarget {
				t.Fatalf("badge %s invalid targets at count=%d: prev=%d next=%d", def.code, c, b.PrevTarget, b.NextTarget)
			}
			if c < b.PrevTarget || c >= b.NextTarget {
				t.Fatalf("badge %s count=%d outside [%d, %d)", def.code, c, b.PrevTarget, b.NextTarget)
			}
			prevLv = b.Level
		}
		// Negative input safety
		for i := 0; i < 50; i++ {
			neg := -rng.Intn(1000) - 1
			b := buildInfiniteBadge(def, neg)
			if b.Level < 0 {
				t.Fatalf("badge %s negative level %d for count=%d", def.code, b.Level, neg)
			}
		}
	}
}

func TestPropertyFiscalHalfChronologicalOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.Local)
	for i := 0; i < 1000; i++ {
		d1 := rng.Intn(18000)
		d2 := d1 + rng.Intn(5000)
		t1 := base.AddDate(0, 0, d1)
		t2 := base.AddDate(0, 0, d2)
		k1, _ := fiscalHalf(t1)
		k2, _ := fiscalHalf(t2)
		if k1 > k2 {
			t.Fatalf("fiscalHalf order broken: %s (%s) > %s (%s)", t1.Format("2006-01-02"), k1, t2.Format("2006-01-02"), k2)
		}
	}
}

func TestPropertyDashboardInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(12345))
	cfg := config.DefaultConfig()
	cfg.Server.LaunchMonth = "2026-10"
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local)

	kbTypes := []string{model.TypeProcedure, model.TypeMemo, model.TypeSOS, model.TypeSummary, ""}
	statuses := []string{model.StatusPublished, model.StatusResolved, model.StatusArchived, model.StatusDraft}
	users := []string{"sato", "tanaka", "suzuki", "yamada", "", "  "}

	for trial := 0; trial < 200; trial++ {
		n := rng.Intn(40)
		articles := make([]model.Article, 0, n)
		for i := 0; i < n; i++ {
			created := time.Time{}
			updated := time.Time{}
			if rng.Intn(10) > 0 {
				created = now.AddDate(0, 0, -rng.Intn(900))
				updated = created.AddDate(0, 0, rng.Intn(400))
				if rng.Intn(15) == 0 {
					// Occasional future timestamp (clock skew)
					updated = now.AddDate(0, 0, rng.Intn(30)+1)
				}
			}
			st := statuses[rng.Intn(len(statuses))]
			archived := st == model.StatusArchived || rng.Intn(6) == 0
			author := users[rng.Intn(len(users))]
			art := model.Article{
				ID:           i + 1,
				KBType:       kbTypes[rng.Intn(len(kbTypes))],
				StatusKind:   st,
				Archived:     archived,
				Author:       author,
				AuthorKey:    author,
				HelpfulCount: rng.Intn(20),
				ViewCount:    rng.Intn(500),
				IsStaleByAge: !archived && !updated.IsZero() && now.Sub(updated) >= cfg.Redmine.StaleDuration(),
				CreatedOn:    created,
				UpdatedOn:    updated,
			}
			articles = append(articles, art)
		}

		d := ComputeDashboard(cfg, articles, "sato", now, map[string]int{"2026-12": rng.Intn(100)}, false)
		if d.FreshRatePct < 0 || d.FreshRatePct > 100 {
			t.Fatalf("trial %d: FreshRatePct out of [0,100]: %d", trial, d.FreshRatePct)
		}
		if d.ResolvedSOS > d.TotalSOS {
			t.Fatalf("trial %d: ResolvedSOS (%d) > TotalSOS (%d)", trial, d.ResolvedSOS, d.TotalSOS)
		}
		if len(d.MonthlyTrends) != 6 {
			t.Fatalf("trial %d: expected 6 monthly trends, got %d", trial, len(d.MonthlyTrends))
		}
		for _, m := range d.MonthlyTrends {
			if m.FreshRatePct < 0 || m.FreshRatePct > 100 {
				t.Fatalf("trial %d: month %s FreshRatePct out of [0,100]: %d", trial, m.Month, m.FreshRatePct)
			}
		}
		if d.BeforeAfter != nil {
			vals := []float64{
				d.BeforeAfter.Before.AvgActivities, d.BeforeAfter.Before.AvgActiveUsers, d.BeforeAfter.Before.AvgResolvedSOS,
				d.BeforeAfter.After.AvgActivities, d.BeforeAfter.After.AvgActiveUsers, d.BeforeAfter.After.AvgResolvedSOS,
			}
			for _, v := range vals {
				if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
					t.Fatalf("trial %d: invalid BeforeAfter avg value: %v", trial, v)
				}
			}
		}
	}
}

func TestPropertySimilarityAndParsers(t *testing.T) {
	rng := rand.New(rand.NewSource(777))
	words := []string{"Coverity", "ビルド", "エラー", "VS2022", "リリース", "手順", "IIS", "認証", "PDF", "翻訳"}

	for trial := 0; trial < 100; trial++ {
		n := rng.Intn(30) + 1
		arts := make([]model.Article, 0, n)
		for i := 0; i < n; i++ {
			arts = append(arts, model.Article{
				ID:          i + 1,
				Subject:     words[rng.Intn(len(words))] + " " + words[rng.Intn(len(words))],
				Description: words[rng.Intn(len(words))] + " " + words[rng.Intn(len(words))],
				Archived:    rng.Intn(4) == 0,
			})
		}
		limit := rng.Intn(10) + 1
		cands := FindSimilarCandidates(arts, words[rng.Intn(len(words))], words[rng.Intn(len(words))], nil, limit)
		if len(cands) > limit {
			t.Fatalf("trial %d: returned %d > limit %d", trial, len(cands), limit)
		}
		for i, c := range cands {
			if c.Score < 0 || c.Score > 1.0001 {
				t.Fatalf("trial %d: score out of range [0,1]: %v", trial, c.Score)
			}
			if i > 0 && c.Score > cands[i-1].Score+1e-9 {
				t.Fatalf("trial %d: results not sorted desc: %v > %v", trial, c.Score, cands[i-1].Score)
			}
		}
	}

	// ParseReactionsJSON must never return negative HelpfulCount or nil Daily map
	malformed := []string{"", "not-json", `{"helpfulCount":-10}`, `{"helpfulCount":-5,"daily":{"a":"2026-01-01"}}`, `null`, `{}`}
	for _, raw := range malformed {
		r := ParseReactionsJSON(raw)
		if r.HelpfulCount < 0 {
			t.Fatalf("ParseReactionsJSON(%q) returned negative HelpfulCount=%d", raw, r.HelpfulCount)
		}
		if r.Daily == nil {
			t.Fatalf("ParseReactionsJSON(%q) returned nil Daily map", raw)
		}
	}
}
