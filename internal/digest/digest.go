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
	GeneratedAt time.Time
	WindowDays  int
	NeedsReview []model.Article
	NewlyAdded  []model.Article
	ResolvedSOS []model.Article
	Spotlight   []model.Article
}

// BuildSummary computes the periodic Teams digest from current board articles.
func BuildSummary(board *model.BoardData, now time.Time, windowDays, maxStale int) Summary {
	if windowDays <= 0 {
		windowDays = 7
	}
	if maxStale <= 0 {
		maxStale = 5
	}
	cutoff := now.Add(-time.Duration(windowDays) * 24 * time.Hour)

	s := Summary{
		GeneratedAt: now,
		WindowDays:  windowDays,
		Spotlight:   board.Spotlight.RecentlyUsed,
	}

	for _, art := range board.Articles {
		if art.Archived {
			continue
		}
		// v1.3: notify stale routine procedures (長期未更新の定型手順書) only to avoid alert fatigue.
		if art.IsRoutine && art.IsStaleByAge {
			s.NeedsReview = append(s.NeedsReview, art)
		}
		if !art.CreatedOn.IsZero() && art.CreatedOn.After(cutoff) {
			s.NewlyAdded = append(s.NewlyAdded, art)
		}
		if art.KBType == model.TypeSOS && art.StatusKind == model.StatusResolved && !art.UpdatedOn.IsZero() && art.UpdatedOn.After(cutoff) {
			s.ResolvedSOS = append(s.ResolvedSOS, art)
		}
	}

	sort.Slice(s.NeedsReview, func(i, j int) bool {
		return s.NeedsReview[i].UpdatedOn.Before(s.NeedsReview[j].UpdatedOn)
	})
	if len(s.NeedsReview) > maxStale {
		s.NeedsReview = s.NeedsReview[:maxStale]
	}

	sort.Slice(s.NewlyAdded, func(i, j int) bool {
		return s.NewlyAdded[i].CreatedOn.After(s.NewlyAdded[j].CreatedOn)
	})

	sort.Slice(s.ResolvedSOS, func(i, j int) bool {
		return s.ResolvedSOS[i].UpdatedOn.After(s.ResolvedSOS[j].UpdatedOn)
	})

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

	staleText := "長期未更新の定型手順書はありません 🎉"
	if len(s.NeedsReview) > 0 {
		grouped := map[string][]model.Article{}
		var owners []string
		for _, a := range s.NeedsReview {
			owner := strings.TrimSpace(a.AssignedTo)
			if owner == "" {
				owner = "担当者未設定"
			}
			if _, ok := grouped[owner]; !ok {
				owners = append(owners, owner)
			}
			grouped[owner] = append(grouped[owner], a)
		}
		sort.Strings(owners)
		var b strings.Builder
		for _, owner := range owners {
			fmt.Fprintf(&b, "**担当: %s**\n", owner)
			for _, a := range grouped[owner] {
				fmt.Fprintf(&b, "- %s（最終更新: %s）\n", formatLink(a), a.UpdatedOn.Format("2006-01-02"))
			}
		}
		staleText = strings.TrimRight(b.String(), "\n")
	}

	newText := buildList(s.NewlyAdded, "該当なし", func(a model.Article) string {
		return fmt.Sprintf("%s（%s / %s）", formatLink(a), a.KBType, a.Author)
	})

	sosText := buildList(s.ResolvedSOS, "該当なし", func(a model.Article) string {
		return fmt.Sprintf("%s（解決済み）", formatLink(a))
	})

	spotText := buildList(s.Spotlight, "該当なし", func(a model.Article) string {
		return fmt.Sprintf("%s（👍 役に立った %d）", formatLink(a), a.HelpfulCount)
	})

	body := []map[string]interface{}{
		{
			"type":   "TextBlock",
			"size":   "Large",
			"weight": "Bolder",
			"text":   fmt.Sprintf("%s 定期ナレッジ・棚卸しダイジェスト（直近%d日間）", cfg.Server.DisplayTitle(), s.WindowDays),
			"wrap":   true,
		},
		{
			"type":     "TextBlock",
			"isSubtle": true,
			"spacing":  "None",
			"text":     fmt.Sprintf("集計日時: %s", s.GeneratedAt.Format("2006-01-02 15:04")),
			"wrap":     true,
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

	addSection(fmt.Sprintf("1. 長期未更新の定型手順書（古い順 上位%d件）", len(s.NeedsReview)), staleText)
	addSection(fmt.Sprintf("2. 今週の新着記事（%d件）", len(s.NewlyAdded)), newText)
	addSection(fmt.Sprintf("3. 解決した困りごと（%d件）", len(s.ResolvedSOS)), sosText)
	addSection("4. 今月のスポットライト（よく使われた記事）", spotText)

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
