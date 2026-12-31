package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config holds all runtime configuration for Redmine Knowledge Hub.
type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Redmine       RedmineConfig       `yaml:"redmine"`
	Projects      []ProjectConfig     `yaml:"projects"`
	CreateRouting CreateRoutingConfig `yaml:"create_routing"`
	Mapping       MappingConfig       `yaml:"mapping"`
	Copilot       CopilotConfig       `yaml:"copilot"`
	Digest        DigestConfig        `yaml:"digest"`
}

type ServerConfig struct {
	ListenAddr     string   `yaml:"listen_addr"`
	BasePath       string   `yaml:"base_path"` // Optional IIS subpath (e.g. "/kb")
	Title          string   `yaml:"title"`
	Subtitle       string   `yaml:"subtitle"`
	PublicURL      string   `yaml:"public_url"`
	TrustedProxies []string `yaml:"trusted_proxies"`
	UserHeader     string   `yaml:"user_header"`
	RateLimitRPM   int      `yaml:"rate_limit_rpm"`
	DataDir        string   `yaml:"data_dir"` // Base directory for relative data files (defaults to config.yaml directory)
	ViewsFile      string   `yaml:"views_file"`
	UserDataFile   string   `yaml:"user_data_file"`
	ReactionsFile  string   `yaml:"reactions_file"`
	StatsSince     string   `yaml:"stats_since"`  // Optional "YYYY-MM-DD" to exclude pre-launch test activity from dashboard stats
	LaunchMonth    string   `yaml:"launch_month"` // Optional "YYYY-MM" for before/after dashboard comparison
}

func (s ServerConfig) DisplayTitle() string {
	if strings.TrimSpace(s.Title) != "" {
		return strings.TrimSpace(s.Title)
	}
	return "社内ナレッジベース"
}

type RedmineConfig struct {
	BaseURL            string            `yaml:"base_url"`
	APIKey             string            `yaml:"api_key"`
	TimeoutSeconds     int               `yaml:"timeout_seconds"`
	CacheTTLSeconds    int               `yaml:"cache_ttl_seconds"`
	StaleDays          int               `yaml:"stale_days"`
	TextFormatting     string            `yaml:"text_formatting"` // "markdown" (default) or "textile"
	SwitchUserEnabled  bool              `yaml:"switch_user_enabled"`
	UserLoginMap       map[string]string `yaml:"user_login_map"`
	AllowedSwitchUsers []string          `yaml:"allowed_switch_users"`
}

func (r RedmineConfig) Timeout() time.Duration {
	if r.TimeoutSeconds <= 0 {
		return 15 * time.Second
	}
	return time.Duration(r.TimeoutSeconds) * time.Second
}

func (r RedmineConfig) CacheTTL() time.Duration {
	if r.CacheTTLSeconds <= 0 {
		return 60 * time.Second
	}
	return time.Duration(r.CacheTTLSeconds) * time.Second
}

func (r RedmineConfig) StaleDuration() time.Duration {
	days := r.StaleDays
	if days <= 0 {
		days = 365
	}
	return time.Duration(days) * 24 * time.Hour
}

func (r RedmineConfig) NormalizedTextFormatting() string {
	if strings.EqualFold(strings.TrimSpace(r.TextFormatting), "textile") {
		return "textile"
	}
	return "markdown"
}

type ProjectConfig struct {
	ID               string `yaml:"id" json:"id"`
	Label            string `yaml:"label" json:"label"`
	Badge            string `yaml:"badge" json:"badge"`
	DefaultKBType    string `yaml:"default_kb_type" json:"defaultKbType"`
	DefaultTrackerID int    `yaml:"default_tracker_id" json:"defaultTrackerId,omitempty"`
	IsRoutine        bool   `yaml:"is_routine" json:"isRoutine"`
}

type CreateRoutingConfig struct {
	RoutineProcedureProject string `yaml:"routine_procedure_project"`
	DefaultProject          string `yaml:"default_project"`
}

type MappingConfig struct {
	Trackers             TrackerMapping      `yaml:"trackers"`
	Statuses             StatusMapping       `yaml:"statuses"`
	CustomFields         CustomFieldsMapping `yaml:"custom_fields"`
	ArticleMacroMap      map[string]string   `yaml:"article_macro_map"`
	CopilotSkillIssueIDs []int               `yaml:"copilot_skill_issue_ids"`
}

type TrackerMapping struct {
	KnowledgeID   int    `yaml:"knowledge_id"`
	KnowledgeName string `yaml:"knowledge_name"`
	SOSID         int    `yaml:"sos_id"`
	SOSName       string `yaml:"sos_name"`
	SummaryID     int    `yaml:"summary_id"`
	SummaryName   string `yaml:"summary_name"`
}

type StatusMapping struct {
	PublishedNames    []string `yaml:"published_names"`
	DraftNames        []string `yaml:"draft_names"`
	ResolvedNames     []string `yaml:"resolved_names"`
	ArchivedNames     []string `yaml:"archived_names"`
	PublishedStatusID int      `yaml:"published_status_id"`
	ArchiveStatusID   int      `yaml:"archive_status_id"`
	ResolvedStatusID  int      `yaml:"resolved_status_id"`
}

type CustomFieldsMapping struct {
	KBTypeID          int    `yaml:"kb_type_id"`
	KBTypeName        string `yaml:"kb_type_name"`
	KBEmojiID         int    `yaml:"kb_emoji_id"`
	KBEmojiName       string `yaml:"kb_emoji_name"`
	KBTagsID          int    `yaml:"kb_tags_id"`
	KBTagsName        string `yaml:"kb_tags_name"`
	KBReactionsJSONID int    `yaml:"kb_reactions_json_id"`
	KBReactionsName   string `yaml:"kb_reactions_json_name"`
	KBStaleFlagID     int    `yaml:"kb_stale_flag_id"`
	KBStaleFlagName   string `yaml:"kb_stale_flag_name"`
	KBSummaryIDsID    int    `yaml:"kb_summary_ids_id"`
	KBSummaryIDsName  string `yaml:"kb_summary_ids_name"`
	KBAnonymousID     int    `yaml:"kb_anonymous_id"`
	KBAnonymousName   string `yaml:"kb_anonymous_name"`
}

type CopilotConfig struct {
	DeepLinkBase  string `yaml:"deep_link_base" json:"deepLinkBase"`
	SearchAgent   string `yaml:"search_agent" json:"searchAgent"`
	SubmitAgent   string `yaml:"submit_agent" json:"submitAgent"`
	DecisionModel string `yaml:"decision_model" json:"decisionModel"`
}

type DigestConfig struct {
	WebhookURL    string `yaml:"webhook_url"`
	PublicURL     string `yaml:"public_url"`
	WindowDays    int    `yaml:"window_days"`
	MaxStaleItems int    `yaml:"max_stale_items"`
}

// DefaultConfig returns a sensible default configuration suitable for demo mode and bootstrapping.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			ListenAddr:     "127.0.0.1:8080",
			Title:          "社内ナレッジベース",
			Subtitle:       "Redmine ベース SECI ナレッジハブ",
			PublicURL:      "http://localhost:8080",
			TrustedProxies: []string{"127.0.0.1", "::1"},
			UserHeader:     "X-Remote-User",
			RateLimitRPM:   120,
		},
		Redmine: RedmineConfig{
			BaseURL:         "https://redmine.example.local",
			TimeoutSeconds:  15,
			CacheTTLSeconds: 60,
			StaleDays:       365,
		},
		Projects: []ProjectConfig{
			{
				ID:            "team_routine",
				Label:         "定型業務",
				Badge:         "定型業務",
				DefaultKBType: "手順書",
				IsRoutine:     true,
			},
			{
				ID:            "team_knowledge",
				Label:         "ナレッジ",
				Badge:         "",
				DefaultKBType: "業務メモ",
				IsRoutine:     false,
			},
		},
		CreateRouting: CreateRoutingConfig{
			RoutineProcedureProject: "team_routine",
			DefaultProject:          "team_knowledge",
		},
		Mapping: MappingConfig{
			Trackers: TrackerMapping{
				KnowledgeName: "ナレッジ",
				SOSName:       "困りごと",
				SummaryName:   "まとめ",
			},
			Statuses: StatusMapping{
				PublishedNames: []string{"公開中", "新規", "進行中", "フィードバック"},
				DraftNames:     []string{"下書き"},
				ResolvedNames:  []string{"解決済み", "終了"},
				ArchivedNames:  []string{"アーカイブ", "却下", "廃止"},
			},
			CustomFields: CustomFieldsMapping{
				KBTypeName:       "kb_type",
				KBEmojiName:      "kb_emoji",
				KBTagsName:       "kb_tags",
				KBReactionsName:  "kb_reactions_json",
				KBStaleFlagName:  "kb_stale_flag",
				KBSummaryIDsName: "kb_summary_ids",
				KBAnonymousName:  "kb_anonymous",
			},
			ArticleMacroMap:      map[string]string{},
			CopilotSkillIssueIDs: []int{2006},
		},
		Copilot: CopilotConfig{
			DeepLinkBase:  "ghapp://session/new",
			DecisionModel: "microsoft-decision-1-1",
		},
		Digest: DigestConfig{
			PublicURL:     "http://localhost:8080",
			WindowDays:    7,
			MaxStaleItems: 5,
		},
	}
}

// Load reads YAML configuration from path and applies environment variable overrides and defaults.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg := DefaultConfig()
	// Reset slices that should be overridden when present in YAML.
	var probe struct {
		Projects []ProjectConfig `yaml:"projects"`
	}
	if err := yaml.Unmarshal(raw, &probe); err == nil && len(probe.Projects) > 0 {
		cfg.Projects = nil
	}
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.ApplyDefaultsAndEnv()
	cfg.resolveDataPaths(path)
	return cfg, nil
}

// resolveDataPaths ensures views_file, user_data_file, and reactions_file default to persistent
// JSON files under data/ (next to config.yaml, or server.data_dir when set) rather than process CWD,
// preventing Windows Service / Task Scheduler runs from writing to System32.
// Existing deployments with legacy root-level JSON files next to config.yaml continue to be picked up seamlessly.
func (c *Config) resolveDataPaths(configPath string) {
	cfgDir := "."
	if absCfg, err := filepath.Abs(configPath); err == nil {
		cfgDir = filepath.Dir(absCfg)
	}
	baseDir := filepath.Join(cfgDir, "data")
	explicitDataDir := false
	if dd := strings.TrimSpace(c.Server.DataDir); dd != "" {
		explicitDataDir = true
		if filepath.IsAbs(dd) {
			baseDir = dd
		} else {
			baseDir = filepath.Join(cfgDir, dd)
		}
	}
	resolveOne := func(val, fallback string) string {
		v := strings.TrimSpace(val)
		if v == "" {
			if !explicitDataDir {
				// Preserve legacy root-level file if it already exists and data/<fallback> does not.
				legacyPath := filepath.Join(cfgDir, fallback)
				newPath := filepath.Join(baseDir, fallback)
				if _, errNew := os.Stat(newPath); errNew != nil {
					if _, errOld := os.Stat(legacyPath); errOld == nil {
						return legacyPath
					}
				}
			}
			return filepath.Join(baseDir, fallback)
		}
		if filepath.IsAbs(v) {
			return v
		}
		if explicitDataDir {
			return filepath.Join(baseDir, v)
		}
		return filepath.Join(cfgDir, v)
	}
	c.Server.ViewsFile = resolveOne(c.Server.ViewsFile, "views.json")
	c.Server.UserDataFile = resolveOne(c.Server.UserDataFile, "user_data.json")
	c.Server.ReactionsFile = resolveOne(c.Server.ReactionsFile, "reactions.json")
}

// ApplyDefaultsAndEnv fills missing values and applies environment overrides.
func (c *Config) ApplyDefaultsAndEnv() {
	if envURL := strings.TrimSpace(os.Getenv("REDMINE_BASE_URL")); envURL != "" {
		c.Redmine.BaseURL = envURL
	}
	if envKey := strings.TrimSpace(os.Getenv("REDMINE_API_KEY")); envKey != "" {
		c.Redmine.APIKey = envKey
	}
	if envWebhook := strings.TrimSpace(os.Getenv("DIGEST_WEBHOOK_URL")); envWebhook != "" {
		c.Digest.WebhookURL = envWebhook
	}

	c.Redmine.BaseURL = strings.TrimRight(strings.TrimSpace(c.Redmine.BaseURL), "/")
	c.Server.PublicURL = strings.TrimRight(strings.TrimSpace(c.Server.PublicURL), "/")
	c.Digest.PublicURL = strings.TrimRight(strings.TrimSpace(c.Digest.PublicURL), "/")
	if c.Digest.PublicURL == "" {
		c.Digest.PublicURL = c.Server.PublicURL
	}
	if c.Server.ListenAddr == "" {
		c.Server.ListenAddr = "127.0.0.1:8080"
	}
	if c.Server.UserHeader == "" {
		c.Server.UserHeader = "X-Remote-User"
	}
	if c.Server.RateLimitRPM <= 0 {
		c.Server.RateLimitRPM = 120
	}
	bp := strings.TrimSpace(c.Server.BasePath)
	bp = strings.TrimRight(bp, "/")
	if bp != "" && !strings.HasPrefix(bp, "/") {
		bp = "/" + bp
	}
	c.Server.BasePath = bp
	if c.Redmine.TimeoutSeconds <= 0 {
		c.Redmine.TimeoutSeconds = 15
	}
	if c.Redmine.CacheTTLSeconds <= 0 {
		c.Redmine.CacheTTLSeconds = 60
	}
	if c.Redmine.StaleDays <= 0 {
		c.Redmine.StaleDays = 365
	}
	if c.Redmine.UserLoginMap == nil {
		c.Redmine.UserLoginMap = map[string]string{}
	}
	if c.Mapping.ArticleMacroMap == nil {
		c.Mapping.ArticleMacroMap = map[string]string{}
	}
	if c.Copilot.DeepLinkBase == "" {
		c.Copilot.DeepLinkBase = "ghapp://session/new"
	}
	if c.Copilot.DecisionModel == "" {
		c.Copilot.DecisionModel = "microsoft-decision-1-1"
	}
	if c.Digest.WindowDays <= 0 {
		c.Digest.WindowDays = 7
	}
	if c.Digest.MaxStaleItems <= 0 {
		c.Digest.MaxStaleItems = 5
	}
	if c.CreateRouting.DefaultProject == "" && len(c.Projects) > 0 {
		c.CreateRouting.DefaultProject = c.Projects[len(c.Projects)-1].ID
	}
	if c.CreateRouting.RoutineProcedureProject == "" && len(c.Projects) > 0 {
		c.CreateRouting.RoutineProcedureProject = c.Projects[0].ID
	}
}

// Validate checks that required settings are valid for live Redmine mode.
func (c *Config) Validate() error {
	if c.Redmine.BaseURL == "" {
		return errors.New("redmine.base_url is required")
	}
	u, err := url.Parse(c.Redmine.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("redmine.base_url must be a valid http(s) URL: %q", c.Redmine.BaseURL)
	}
	if strings.TrimSpace(c.Redmine.APIKey) == "" {
		return errors.New("redmine.api_key (or REDMINE_API_KEY env) is required")
	}
	if len(c.Projects) == 0 {
		return errors.New("at least one project must be configured in projects[]")
	}
	seen := make(map[string]bool, len(c.Projects))
	for _, p := range c.Projects {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			return errors.New("project.id must not be empty")
		}
		if seen[id] {
			return fmt.Errorf("duplicate project.id %q", id)
		}
		seen[id] = true
	}
	if c.CreateRouting.RoutineProcedureProject != "" && !seen[c.CreateRouting.RoutineProcedureProject] {
		return fmt.Errorf("create_routing.routine_procedure_project %q is not in projects[]", c.CreateRouting.RoutineProcedureProject)
	}
	if c.CreateRouting.DefaultProject != "" && !seen[c.CreateRouting.DefaultProject] {
		return fmt.Errorf("create_routing.default_project %q is not in projects[]", c.CreateRouting.DefaultProject)
	}
	return nil
}

// FindProject returns the project config for a given project identifier (case-insensitive).
func (c *Config) FindProject(id string) (ProjectConfig, bool) {
	needle := strings.ToLower(strings.TrimSpace(id))
	for _, p := range c.Projects {
		if strings.ToLower(strings.TrimSpace(p.ID)) == needle {
			return p, true
		}
	}
	return ProjectConfig{}, false
}

// ResolveRedmineLogin maps a web/MCP username to a validated Redmine login for X-Redmine-Switch-User.
func (c *Config) ResolveRedmineLogin(user string) string {
	if !c.Redmine.SwitchUserEnabled {
		return ""
	}
	u := strings.TrimSpace(user)
	if u == "" || strings.EqualFold(u, "guest") || strings.EqualFold(u, "demo-user") {
		return ""
	}
	login := u
	if mapped, ok := c.Redmine.UserLoginMap[strings.ToLower(u)]; ok && strings.TrimSpace(mapped) != "" {
		login = strings.TrimSpace(mapped)
	} else if mapped, ok := c.Redmine.UserLoginMap[u]; ok && strings.TrimSpace(mapped) != "" {
		login = strings.TrimSpace(mapped)
	}
	if len(c.Redmine.AllowedSwitchUsers) > 0 {
		allowed := false
		for _, a := range c.Redmine.AllowedSwitchUsers {
			if strings.EqualFold(strings.TrimSpace(a), login) {
				allowed = true
				break
			}
		}
		if !allowed {
			return ""
		}
	}
	return login
}

// ResolveCreateProject enforces server-side project routing based on article kind & routine flag.
func (c *Config) ResolveCreateProject(kbType string, isRoutine bool) (ProjectConfig, error) {
	targetID := c.CreateRouting.DefaultProject
	if isRoutine && strings.TrimSpace(kbType) == "手順書" && c.CreateRouting.RoutineProcedureProject != "" {
		targetID = c.CreateRouting.RoutineProcedureProject
	}
	if p, ok := c.FindProject(targetID); ok {
		return p, nil
	}
	if len(c.Projects) > 0 {
		return c.Projects[0], nil
	}
	return ProjectConfig{}, errors.New("no configured target project")
}
