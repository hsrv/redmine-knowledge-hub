package report

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

// Row holds monthly adoption metrics for CLI reporting.
type Row struct {
	Month        string
	Created      int
	Comments     int
	Activities   int
	ActiveUsers  int
	ResolvedSOS  int
	Views        int
	FreshRatePct int
}

// BuildMonthlyRows computes monthly metrics for the last N calendar months ending at now.
func BuildMonthlyRows(cfg *config.Config, articles []model.Article, monthlyViews map[string]int, now time.Time, months int) []Row {
	if months <= 0 {
		months = 6
	}
	if months > 36 {
		months = 36
	}
	staleDur := 365 * 24 * time.Hour
	if cfg != nil {
		staleDur = cfg.Redmine.StaleDuration()
	}

	type bucket struct {
		row      Row
		monthEnd time.Time
		users    map[string]bool
	}
	buckets := make([]*bucket, months)
	byMonth := make(map[string]*bucket, months)
	base := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	for i := 0; i < months; i++ {
		m := base.AddDate(0, -(months-1-i), 0)
		end := m.AddDate(0, 1, 0).Add(-time.Second)
		if i == months-1 {
			end = now
		}
		ym := m.Format("2006-01")
		b := &bucket{
			row:      Row{Month: ym},
			monthEnd: end,
			users:    map[string]bool{},
		}
		buckets[i] = b
		byMonth[ym] = b
	}

	var nonArchived []model.Article
	for _, a := range articles {
		if a.Archived {
			continue
		}
		nonArchived = append(nonArchived, a)
		if !a.CreatedOn.IsZero() {
			if b, ok := byMonth[a.CreatedOn.Format("2006-01")]; ok {
				b.row.Created++
				b.row.Activities++
				if a.AuthorKey != "" {
					b.users[a.AuthorKey] = true
				}
			}
		}
		if !a.UpdatedOn.IsZero() && a.UpdatedOn.Sub(a.CreatedOn) > 24*time.Hour {
			if b, ok := byMonth[a.UpdatedOn.Format("2006-01")]; ok {
				b.row.Activities++
				if a.AuthorKey != "" {
					b.users[a.AuthorKey] = true
				}
			}
		}
		if a.KBType == model.TypeSOS && a.StatusKind == model.StatusResolved && !a.UpdatedOn.IsZero() {
			if b, ok := byMonth[a.UpdatedOn.Format("2006-01")]; ok {
				b.row.ResolvedSOS++
			}
		}
		for _, j := range a.Journals {
			if !j.CreatedOn.IsZero() {
				if b, ok := byMonth[j.CreatedOn.Format("2006-01")]; ok {
					b.row.Comments++
					b.row.Activities++
					if k := strings.ToLower(strings.TrimSpace(j.Author)); k != "" {
						b.users[k] = true
					}
				}
			}
		}
	}

	out := make([]Row, 0, months)
	for _, b := range buckets {
		b.row.ActiveUsers = len(b.users)
		if monthlyViews != nil {
			b.row.Views = monthlyViews[b.row.Month]
		}
		existed, fresh := 0, 0
		for _, a := range nonArchived {
			if !a.CreatedOn.IsZero() && a.CreatedOn.After(b.monthEnd) {
				continue
			}
			existed++
			ref := a.UpdatedOn
			if ref.IsZero() || ref.After(b.monthEnd) {
				ref = a.CreatedOn
			}
			if !ref.IsZero() && b.monthEnd.Sub(ref) < staleDur {
				fresh++
			}
		}
		if existed > 0 {
			b.row.FreshRatePct = (fresh * 100) / existed
		}
		out = append(out, b.row)
	}
	return out
}

// FormatMarkdown renders monthly rows as a GitHub-flavored Markdown table.
func FormatMarkdown(rows []Row) string {
	var sb strings.Builder
	sb.WriteString("| 月 | 新規記事 | コメント | 活動合計 | 参加人数 | 困りごと解決 | 閲覧数(PV) | ナレッジ鮮度率 |\n")
	sb.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("| %s | %d | %d | %d | %d | %d | %d | %d%% |\n",
			r.Month, r.Created, r.Comments, r.Activities, r.ActiveUsers, r.ResolvedSOS, r.Views, r.FreshRatePct))
	}
	return sb.String()
}

// FormatCSV renders monthly rows as UTF-8 CSV (with Excel-friendly BOM).
func FormatCSV(rows []Row) string {
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"month", "created", "comments", "activities", "active_users", "resolved_sos", "views", "fresh_rate_pct"})
	for _, r := range rows {
		_ = w.Write([]string{
			r.Month,
			strconv.Itoa(r.Created),
			strconv.Itoa(r.Comments),
			strconv.Itoa(r.Activities),
			strconv.Itoa(r.ActiveUsers),
			strconv.Itoa(r.ResolvedSOS),
			strconv.Itoa(r.Views),
			strconv.Itoa(r.FreshRatePct),
		})
	}
	w.Flush()
	return buf.String()
}
