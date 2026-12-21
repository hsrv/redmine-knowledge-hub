package digest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/redmine"
)

func TestBuildSummaryAndAdaptiveCard(t *testing.T) {
	cfg := config.DefaultConfig()
	demo := redmine.NewDemoStore(cfg)
	raw, _ := demo.ListRawIssues(context.Background())
	now := time.Now().UTC()
	board := redmine.BuildBoardData(cfg, raw, "tester", true, now)

	summary := BuildSummary(board, now, 7, 10)
	if len(summary.NeedsReview) == 0 {
		t.Fatalf("expected at least one stale/needs-review article in demo digest")
	}

	card := BuildTeamsAdaptiveCard(cfg, summary)
	rawJSON, err := json.Marshal(card)
	if err != nil {
		t.Fatalf("marshal card: %v", err)
	}
	text := string(rawJSON)
	if !strings.Contains(text, "AdaptiveCard") || !strings.Contains(text, "長期未更新の定型手順書") {
		t.Fatalf("unexpected AdaptiveCard content: %s", text)
	}
}
