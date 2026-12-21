package reactions

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

func TestPropertyReactionsStateMachine(t *testing.T) {
	rng := rand.New(rand.NewSource(2026))
	s := NewStore("")
	users := []string{"sato", "tanaka", "suzuki", "  SATO ", ""}
	baseDay := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)

	for step := 0; step < 500; step++ {
		artID := rng.Intn(5) + 1
		u := users[rng.Intn(len(users))]
		day := baseDay.AddDate(0, 0, rng.Intn(10))

		before, _ := s.Get(artID)
		added1, mid := s.Toggle(artID, u, day)
		if mid.HelpfulCount < 0 {
			t.Fatalf("step %d: HelpfulCount became negative: %d", step, mid.HelpfulCount)
		}
		// Toggling the exact same (artID, user, day) twice must be an involution on HelpfulCount!
		added2, after := s.Toggle(artID, u, day)
		if added1 == added2 {
			t.Fatalf("step %d: consecutive same-day toggles returned same added=%v", step, added1)
		}
		if after.HelpfulCount != before.HelpfulCount {
			t.Fatalf("step %d: double toggle did not restore HelpfulCount: before=%d mid=%d after=%d",
				step, before.HelpfulCount, mid.HelpfulCount, after.HelpfulCount)
		}
	}
}

func TestPropertyCorruptDiskStateNeverYieldsNegativeCount(t *testing.T) {
	file := filepath.Join(t.TempDir(), "reactions.json")
	if err := os.WriteFile(file, []byte(`{"1001":{"helpfulCount":-99,"daily":{}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewStore(file)
	r, ok := s.Get(1001)
	if !ok {
		t.Fatal("expected article 1001 to load")
	}
	if r.HelpfulCount < 0 {
		t.Fatalf("loaded negative HelpfulCount=%d from disk", r.HelpfulCount)
	}

	// Also SeedIfMissing with negative HelpfulCount must not store negative count
	s.SeedIfMissing(2002, model.Reactions{HelpfulCount: -5, Daily: map[string]string{}})
	if r2, ok2 := s.Get(2002); ok2 && r2.HelpfulCount < 0 {
		t.Fatalf("SeedIfMissing stored negative HelpfulCount=%d", r2.HelpfulCount)
	}
}
