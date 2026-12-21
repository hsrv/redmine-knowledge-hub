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
	now := time.Now()
	board := redmine.BuildBoardData(cfg, raw, "tester", true, now)

	summary := BuildSummary(board, now, 7, 10)
	if len(summary.OpenSOS) == 0 {
		t.Fatalf("expected at least one open SOS article in demo digest")
	}

	card := BuildTeamsAdaptiveCard(cfg, summary)
	rawJSON, err := json.Marshal(card)
	if err != nil {
		t.Fatalf("marshal card: %v", err)
	}
	text := string(rawJSON)
	for _, want := range []string{"AdaptiveCard", "ダッシュボード概況（直近30日）", "今週の新着記事", "回答待ちの困りごと", "ナレッジサイトを開く"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in AdaptiveCard: %s", want, text)
		}
	}
}
