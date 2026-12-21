package report

import (
	"strings"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

func TestBuildAndFormatMonthlyReport(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	articles := []model.Article{
		{
			ID:        1,
			KBType:    model.TypeProcedure,
			AuthorKey: "sato",
			CreatedOn: now.AddDate(0, 0, -5),
			UpdatedOn: now.AddDate(0, 0, -1),
		},
		{
			ID:         2,
			KBType:     model.TypeSOS,
			StatusKind: model.StatusResolved,
			AuthorKey:  "tanaka",
			CreatedOn:  now.AddDate(0, -1, 0),
			UpdatedOn:  now.AddDate(0, 0, -2),
		},
	}
	views := map[string]int{"2026-12": 42}
	rows := BuildMonthlyRows(config.DefaultConfig(), articles, views, now, 3)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	last := rows[2]
	if last.Month != "2026-12" || last.Created != 1 || last.ResolvedSOS != 1 || last.Views != 42 || last.FreshRatePct != 100 {
		t.Fatalf("unexpected last month row: %+v", last)
	}
	md := FormatMarkdown(rows)
	if !strings.Contains(md, "| 2026-12 | 1 |") {
		t.Fatalf("unexpected markdown output:\n%s", md)
	}
	csvOut := FormatCSV(rows)
	if !strings.HasPrefix(csvOut, "\xEF\xBB\xBFmonth,created") || !strings.Contains(csvOut, "2026-12,1,") {
		t.Fatalf("unexpected csv output:\n%s", csvOut)
	}
}
