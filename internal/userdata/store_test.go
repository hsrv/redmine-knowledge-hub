package userdata

import (
	"path/filepath"
	"testing"
)

func TestStoreToggleFavoriteAndPersistence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "user_data.json")
	s := NewStore(file)

	// Add favorites
	isFav, favs := s.ToggleFavorite("Sato", 1001)
	if !isFav || len(favs) != 1 || favs[0] != 1001 {
		t.Fatalf("expected favorite 1001 added, got isFav=%v favs=%v", isFav, favs)
	}
	isFav, favs = s.ToggleFavorite("sato", 2002)
	if !isFav || len(favs) != 2 {
		t.Fatalf("expected 2 favorites, got isFav=%v favs=%v", isFav, favs)
	}

	// User isolation
	if other := s.Get("tanaka"); len(other.Favorites) != 0 {
		t.Fatalf("expected isolated empty favorites for tanaka, got %v", other.Favorites)
	}

	// Remove favorite
	isFav, favs = s.ToggleFavorite("sato", 1001)
	if isFav || len(favs) != 1 || favs[0] != 2002 {
		t.Fatalf("expected only 2002 remaining, got isFav=%v favs=%v", isFav, favs)
	}

	// Reload from disk
	s.Flush()
	reloaded := NewStore(file)
	got := reloaded.Get("SATO")
	if len(got.Favorites) != 1 || got.Favorites[0] != 2002 {
		t.Fatalf("expected persisted [2002], got %v", got.Favorites)
	}
}
