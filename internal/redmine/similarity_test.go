package redmine

import (
	"context"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

func TestFindSimilarCandidatesAcrossProjects(t *testing.T) {
	cfg := config.DefaultConfig()
	demo := NewDemoStore(cfg)
	raw, _ := demo.ListRawIssues(context.Background())
	board := BuildBoardData(cfg, raw, "tester", true, time.Now().UTC())

	// Query about Coverity static analysis should find #1002 (team_routine) and #2006 (team_knowledge), excluding archived #2008.
	cands := FindSimilarCandidates(
		board.Articles,
		"Coverity 静的解析の実行手順とトリアージ方法",
		"cov-build や cov-analyze を使った解析手順",
		[]string{"Coverity"},
		5,
	)
	if len(cands) == 0 {
		t.Fatalf("expected similar candidates for Coverity query")
	}
	if cands[0].ID != 1002 {
		t.Fatalf("expected top hit to be #1002, got #%d (%s)", cands[0].ID, cands[0].Subject)
	}
	for _, c := range cands {
		if c.ID == 2008 {
			t.Fatalf("archived article #2008 must be excluded from duplicate candidates")
		}
	}
}
