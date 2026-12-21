package reactions

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

func TestStoreToggleDailyAndPersistence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "reactions.json")
	s := NewStore(file)

	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)
	day2 := day1.Add(24 * time.Hour)

	// 1st click on day1 -> +1
	added, r := s.Toggle(1001, "Tanaka", day1)
	if !added || r.HelpfulCount != 1 || r.Daily["tanaka"] != "2026-12-20" {
		t.Fatalf("unexpected 1st toggle: added=%v r=%+v", added, r)
	}

	// 2nd click same day -> undo (-1)
	added, r = s.Toggle(1001, "tanaka", day1)
	if added || r.HelpfulCount != 0 || r.Daily["tanaka"] != "" {
		t.Fatalf("expected same-day undo: added=%v r=%+v", added, r)
	}

	// Re-click day1, then click again on day2 -> count becomes 2
	s.Toggle(1001, "tanaka", day1)
	added, r = s.Toggle(1001, "tanaka", day2)
	if !added || r.HelpfulCount != 2 || r.Daily["tanaka"] != "2026-12-21" {
		t.Fatalf("expected next-day re-add: added=%v r=%+v", added, r)
	}

	// Reload from disk and verify persistence
	s.Flush()
	reloaded := NewStore(file)
	got, ok := reloaded.Get(1001)
	if !ok || got.HelpfulCount != 2 || got.Daily["tanaka"] != "2026-12-21" {
		t.Fatalf("persistence mismatch: ok=%v got=%+v", ok, got)
	}
}

func TestStoreSeedIfMissingDoesNotOverwrite(t *testing.T) {
	s := NewStore("")
	day := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)

	s.SeedIfMissing(2001, model.Reactions{HelpfulCount: 5, Daily: map[string]string{"sato": "2026-12-10"}})
	got, ok := s.Get(2001)
	if !ok || got.HelpfulCount != 5 {
		t.Fatalf("expected seeded count 5, got %+v", got)
	}

	s.Toggle(2001, "suzuki", day)
	// Re-seeding must not clobber local state
	s.SeedIfMissing(2001, model.Reactions{HelpfulCount: 1, Daily: map[string]string{}})
	got, _ = s.Get(2001)
	if got.HelpfulCount != 6 {
		t.Fatalf("SeedIfMissing overwrote local state: got %+v", got)
	}
}

func TestStoreConcurrentToggle(t *testing.T) {
	s := NewStore("")
	day := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	var wg sync.WaitGroup
	users := []string{"u1", "u2", "u3", "u4", "u5", "u6", "u7", "u8"}
	for _, u := range users {
		u := u
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Toggle(3001, u, day)
		}()
	}
	wg.Wait()
	got, ok := s.Get(3001)
	if !ok || got.HelpfulCount != len(users) {
		t.Fatalf("expected %d concurrent reactions, got %+v", len(users), got)
	}
}
