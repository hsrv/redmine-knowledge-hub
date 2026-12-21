package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultAndRouting(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Redmine.APIKey = "secret-key"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid default config, got error: %v", err)
	}

	// Routine procedure -> team_routine
	p, err := cfg.ResolveCreateProject("手順書", true)
	if err != nil {
		t.Fatalf("ResolveCreateProject failed: %v", err)
	}
	if p.ID != "team_routine" {
		t.Fatalf("expected team_routine for routine procedure, got %q", p.ID)
	}

	// Non-routine procedure -> team_knowledge
	p, err = cfg.ResolveCreateProject("手順書", false)
	if err != nil {
		t.Fatalf("ResolveCreateProject failed: %v", err)
	}
	if p.ID != "team_knowledge" {
		t.Fatalf("expected team_knowledge for non-routine procedure, got %q", p.ID)
	}

	// Memo even if routine flag accidentally true -> team_knowledge
	p, err = cfg.ResolveCreateProject("業務メモ", true)
	if err != nil {
		t.Fatalf("ResolveCreateProject failed: %v", err)
	}
	if p.ID != "team_knowledge" {
		t.Fatalf("expected team_knowledge for memo, got %q", p.ID)
	}
}

func TestLoadFromYAML(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "config.yaml")
	content := `
server:
  listen_addr: "127.0.0.1:9090"
  title: "Test KB"
redmine:
  base_url: "https://redmine.test.local/"
  api_key: "abc123"
projects:
  - id: "p_tpl"
    label: "定型業務"
    badge: "定型業務"
    default_kb_type: "手順書"
    is_routine: true
  - id: "p_kb"
    label: "ナレッジ"
    default_kb_type: "業務メモ"
    is_routine: false
create_routing:
  routine_procedure_project: "p_tpl"
  default_project: "p_kb"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if cfg.Redmine.BaseURL != "https://redmine.test.local" {
		t.Fatalf("expected trimmed base_url, got %q", cfg.Redmine.BaseURL)
	}
	if len(cfg.Projects) != 2 {
		t.Fatalf("expected 2 projects, got %d", len(cfg.Projects))
	}
}
