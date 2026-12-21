package config

import (
	"strings"
	"testing"
)

// FuzzResolveCreateProject verifies the server-side routing invariant:
// ONLY ("手順書" && isRoutine == true) routes to routine_procedure_project;
// all other combinations MUST route to default_project.
func FuzzResolveCreateProject(f *testing.F) {
	f.Add("手順書", true)
	f.Add("手順書", false)
	f.Add("業務メモ", true)
	f.Add("困りごと", true)
	f.Add("まとめ", true)
	f.Add("", false)
	f.Add("  手順書  ", true)

	cfg := DefaultConfig()
	f.Fuzz(func(t *testing.T, kbType string, isRoutine bool) {
		proj, err := cfg.ResolveCreateProject(kbType, isRoutine)
		if err != nil {
			t.Fatalf("ResolveCreateProject returned error for (%q, %v): %v", kbType, isRoutine, err)
		}
		got := proj.ID
		expectRoutine := isRoutine && strings.TrimSpace(kbType) == "手順書"
		if expectRoutine && got != cfg.CreateRouting.RoutineProcedureProject {
			t.Fatalf("expected routine project for (%q, true), got %q", kbType, got)
		}
		if !expectRoutine && got != cfg.CreateRouting.DefaultProject {
			t.Fatalf("expected default project for (%q, %v), got %q", kbType, isRoutine, got)
		}
	})
}
