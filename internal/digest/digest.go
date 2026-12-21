package digest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

// Summary holds the periodic knowledge digest sections for Microsoft Teams notification.
type Summary struct {
	GeneratedAt    time.Time
	WindowDays     int
	Dashboard      model.DashboardData
	NewlyAdded     []model.Article
	OpenSOS        []model.Article
	RecentLevelUps []model.RecentLevelUp
}

// BuildSummary computes the weekly Teams digest from current board articles and dashboard KPIs.
func BuildSummary(board *model.BoardData, now time.Time, windowDays, maxItems int) Summary {
	if windowDays <= 0 {
		windowDays = 7
	}
	if maxItems <= 0 {
		maxItems = 5
	}
	cutoff := now.Add(-time.Duration(windowDays) * 24 * time.Hour)

	s := Summary{
		GeneratedAt:    now,
		WindowDays:     windowDays,
		Dashboard:      board.Dashboard,
		RecentLevelUps: board.Dashboard.RecentLevelUps,
	}

	for _, art := range board.Articles {
		if art.Archived {
			continue
		}
		if !art.CreatedOn.IsZero() && art.CreatedOn.After(cutoff) {
			s.NewlyAdded = append(s.NewlyAdded, art)
		}
		if art.KBType == model.TypeSOS && art.StatusKind != model.StatusResolved {
			s.OpenSOS = append(s.OpenSOS, art)
		}
	}

	sort.Slice(s.NewlyAdded, func(i, j int) bool {
		return s.NewlyAdded[i].CreatedOn.After(s.NewlyAdded[j].CreatedOn)
	})
	if len(s.NewlyAdded) > maxItems {
		s.NewlyAdded = s.NewlyAdded[:maxItems]
	}

	sort.Slice(s.OpenSOS, func(i, j int) bool {
		return s.OpenSOS[i].UpdatedOn.After(s.OpenSOS[j].UpdatedOn)
	})
	if len(s.OpenSOS) > maxItems {
		s.OpenSOS = s.OpenSOS[:maxItems]
	}

	return s
}

// BuildTeamsAdaptiveCard constructs a Microsoft Teams Workflows Adaptive Card v1.4 payload.
func BuildTeamsAdaptiveCard(cfg *config.Config, s Summary) map[string]interface{} {
	publicURL := strings.TrimRight(cfg.Digest.PublicURL, "/")

	formatLink := func(a model.Article) string {
		label := fmt.Sprintf("%s %s", a.Emoji, a.Subject)
		if publicURL != "" {
			return fmt.Sprintf("[%s](%s/?article=%d)", label, publicURL, a.ID)
		}
		if a.RedmineURL != "" {
			return fmt.Sprintf("[%s](%s)", label, a.RedmineURL)
		}
		return label
	}

	buildList := func(items []model.Article, empty string, row func(model.Article) string) string {
		if len(items) == 0 {
			return empty
		}
		var b strings.Builder
		for _, it := range items {
			b.WriteString("- ")
			b.WriteString(row(it))
			b.WriteString("\n")
		}
		return strings.TrimRight(b.String(), "\n")
	}

	newText := buildList(s.NewlyAdded, "今週の新着記事はありません", func(a model.Article) string {
		return fmt.Sprintf("%s（%s / %s）", formatLink(a), a.KBType, a.Author)
	})

	openSOSText := buildList(s.OpenSOS, "", func(a model.Article) string {
		return fmt.Sprintf("%s（%s / %s）", formatLink(a), a.Author, a.UpdatedOn.Format("01/02"))
	})

	levelUpText := ""
	if len(s.RecentLevelUps) > 0 {
		type grp struct {
			label  string
			people []string
		}
		var groups []*grp
		byCode := map[string]*grp{}
		for _, lu := range s.RecentLevelUps {
			g, ok := byCode[lu.Code]
			if !ok {
				g = &grp{label: lu.Label}
				byCode[lu.Code] = g
				groups = append(groups, g)
			}
			g.people = append(g.people, fmt.Sprintf("%s（Lv.%d）", lu.Author, lu.Level))
		}
		var b strings.Builder
		for _, g := range groups {
			fmt.Fprintf(&b, "- **%s**: %s\n", g.label, strings.Join(g.people, " / "))
		}
		levelUpText = strings.TrimRight(b.String(), "\n")
	}

	d := s.Dashboard
	body := []map[string]interface{}{
		{
			"type":   "TextBlock",
			"size":   "Large",
			"weight": "Bolder",
			"text":   fmt.Sprintf("%s 週次ナレッジダイジェスト（直近%d日間）", cfg.Server.DisplayTitle(), s.WindowDays),
			"wrap":   true,
		},
		{
			"type":     "TextBlock",
			"isSubtle": true,
			"spacing":  "None",
			"text":     fmt.Sprintf("集計日時: %s", s.GeneratedAt.Format("2006-01-02 15:04")),
			"wrap":     true,
		},
		{
			"type":      "TextBlock",
			"weight":    "Bolder",
			"separator": true,
			"spacing":   "Medium",
			"text":      "ダッシュボード概況（直近30日）",
			"wrap":      true,
		},
		{
			"type": "FactSet",
			"facts": []map[string]string{
				{"title": "参加人数", "value": fmt.Sprintf("%d人（執筆・更新・コメント・👍）", d.ActiveUsers30d)},
				{"title": "閲覧数", "value": fmt.Sprintf("%d PV（累計 %d PV）", d.Views30d, d.TotalViews)},
				{"title": "活動件数", "value": fmt.Sprintf("%d件（新規・更新・コメント）", d.MonthlyFlow30d)},
				{"title": "役に立った", "value": fmt.Sprintf("%d回（累計 %d回）", d.Helpful30d, d.TotalHelpful)},
				{"title": "回答待ち", "value": fmt.Sprintf("%d件（解決済み %d件）", d.OpenSOS, d.ResolvedSOS)},
			},
		},
	}

	addSection := func(heading, content string) {
		body = append(body,
			map[string]interface{}{
				"type":      "TextBlock",
				"weight":    "Bolder",
				"separator": true,
				"spacing":   "Medium",
				"text":      heading,
				"wrap":      true,
			},
			map[string]interface{}{
				"type": "TextBlock",
				"text": content,
				"wrap": true,
			},
		)
	}

	addSection(fmt.Sprintf("今週の新着記事（%d件）", len(s.NewlyAdded)), newText)
	if openSOSText != "" {
		addSection(fmt.Sprintf("回答待ちの困りごと（%d件）", len(s.OpenSOS)), openSOSText)
	}
	if levelUpText != "" {
		addSection("今週のレベルアップ", levelUpText)
	}

	card := map[string]interface{}{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.4",
		"body":    body,
	}

	if publicURL != "" {
		card["actions"] = []map[string]interface{}{
			{
				"type":  "Action.OpenUrl",
				"title": "ナレッジサイトを開く",
				"url":   publicURL,
			},
		}
	}

	return map[string]interface{}{
		"type": "message",
		"attachments": []map[string]interface{}{
			{
				"contentType": "application/vnd.microsoft.card.adaptive",
				"contentUrl":  nil,
				"content":     card,
			},
		},
	}
}

// BuildMilestoneAdaptiveCard builds a celebratory Teams Adaptive Card when an article hits a PV milestone (e.g., 100 views).
func BuildMilestoneAdaptiveCard(cfg *config.Config, art model.Article, milestone int) map[string]interface{} {
	publicURL := strings.TrimRight(cfg.Digest.PublicURL, "/")
	articleURL := art.RedmineURL
	if publicURL != "" {
		articleURL = fmt.Sprintf("%s/?article=%d", publicURL, art.ID)
	}
	card := map[string]interface{}{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.4",
		"body": []map[string]interface{}{
			{
				"type":   "TextBlock",
				"size":   "Medium",
				"weight": "Bolder",
				"text":   fmt.Sprintf("🎉 %d アクセス達成！", milestone),
				"wrap":   true,
			},
			{
				"type": "TextBlock",
				"text": fmt.Sprintf("%s **%s**（作成者: %s）が **%d アクセス** を突破しました。", art.Emoji, art.Subject, art.Author, milestone),
				"wrap": true,
			},
		},
	}
	if articleURL != "" {
		card["actions"] = []map[string]interface{}{
			{
				"type":  "Action.OpenUrl",
				"title": "記事を開く",
				"url":   articleURL,
			},
		}
	}
	return map[string]interface{}{
		"type": "message",
		"attachments": []map[string]interface{}{
			{
				"contentType": "application/vnd.microsoft.card.adaptive",
				"contentUrl":  nil,
				"content":     card,
			},
		},
	}
}

// SendTeamsWebhook posts the Adaptive Card payload to a Microsoft Teams Workflows Webhook.
func SendTeamsWebhook(ctx context.Context, webhookURL string, payload map[string]interface{}, timeout time.Duration) error {
	webhookURL = strings.TrimSpace(webhookURL)
	if webhookURL == "" {
		return errors.New("digest.webhook_url (or DIGEST_WEBHOOK_URL env) is required")
	}
	u, err := url.Parse(webhookURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("invalid digest webhook URL: %q", webhookURL)
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("teams webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}
