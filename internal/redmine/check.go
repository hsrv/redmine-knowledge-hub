package redmine

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

// CheckConfig validates config.yaml and tests connectivity to every configured Redmine project.
func CheckConfig(ctx context.Context, cfg *config.Config) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("config validation failed: %w", err)
	}
	client := NewLiveClient(cfg)

	for _, p := range cfg.Projects {
		u := fmt.Sprintf("%s/projects/%s.json", cfg.Redmine.BaseURL, url.PathEscape(p.ID))
		var resp struct {
			Project struct {
				ID         int    `json:"id"`
				Identifier string `json:"identifier"`
				Name       string `json:"name"`
			} `json:"project"`
		}
		if err := client.doJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
			return fmt.Errorf("project %q check failed: %w", p.ID, err)
		}
		fmt.Printf("[OK] Project %q -> %s (id=%d)\n", p.ID, resp.Project.Name, resp.Project.ID)
	}

	issues, err := client.ListRawIssues(ctx)
	if err != nil {
		return fmt.Errorf("issue listing check failed: %w", err)
	}
	fmt.Printf("[OK] Fetched %d total issues across %d projects\n", len(issues), len(cfg.Projects))
	return nil
}
