package userdata

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// UserPrefs stores per-user favorites.
type UserPrefs struct {
	Favorites []int `json:"favorites"`
}

// Store persists per-user preferences in a lightweight JSON file (user_data.json)
// with optional 7-day daily backup rotation so data survives PC/browser changes without a DB.
type Store struct {
	mu           sync.RWMutex
	filePath     string
	lastBackupAt string
	users        map[string]*UserPrefs
	resolveUser  func(string) string
	dirty        bool
	saveTimer    *time.Timer
}

func NewStore(filePath string) *Store {
	s := &Store{
		filePath: strings.TrimSpace(filePath),
		users:    make(map[string]*UserPrefs),
	}
	if s.filePath != "" {
		s.load()
	}
	return s
}

// SetUserResolver sets a canonical user-key resolver (e.g. from redmine.user_login_map)
// and merges any already-loaded alias keys so favorites survive auth/login migrations.
func (s *Store) SetUserResolver(fn func(string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveUser = fn
	if fn == nil || len(s.users) == 0 {
		return
	}
	merged := make(map[string]*UserPrefs, len(s.users))
	for k, p := range s.users {
		ck := s.canonKeyLocked(k)
		dst, ok := merged[ck]
		if !ok {
			cp := make([]int, len(p.Favorites))
			copy(cp, p.Favorites)
			merged[ck] = &UserPrefs{Favorites: cp}
			continue
		}
		seen := make(map[int]bool, len(dst.Favorites))
		for _, id := range dst.Favorites {
			seen[id] = true
		}
		for _, id := range p.Favorites {
			if !seen[id] {
				dst.Favorites = append(dst.Favorites, id)
				seen[id] = true
			}
		}
	}
	s.users = merged
}

func (s *Store) canonKeyLocked(u string) string {
	n := normalizeUser(u)
	if s.resolveUser != nil {
		if r := strings.TrimSpace(s.resolveUser(n)); r != "" {
			return r
		}
	}
	return n
}

func normalizeUser(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	if u == "" {
		return "guest"
	}
	return u
}

func (s *Store) load() {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		return
	}
	if s.parseIntoMemory(raw) {
		return
	}
	corruptPath := s.filePath + ".corrupt." + time.Now().Format("20060102-150405")
	_ = os.WriteFile(corruptPath, raw, 0o644)
	log.Printf("userdata: corrupted JSON in %s (saved copy to %s); attempting .bak recovery", s.filePath, corruptPath)
	matches, _ := filepath.Glob(s.filePath + ".*.bak")
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))
	for _, bak := range matches {
		if bakRaw, err := os.ReadFile(bak); err == nil && s.parseIntoMemory(bakRaw) {
			log.Printf("userdata: recovered state from backup %s", bak)
			return
		}
	}
	log.Printf("userdata: no valid backup found for %s; starting empty", s.filePath)
}

func (s *Store) parseIntoMemory(raw []byte) bool {
	var disk map[string]*UserPrefs
	if err := json.Unmarshal(raw, &disk); err != nil {
		return false
	}
	for k, v := range disk {
		if v == nil {
			continue
		}
		if v.Favorites == nil {
			v.Favorites = []int{}
		}
		s.users[normalizeUser(k)] = v
	}
	return true
}

func (s *Store) saveLocked() {
	if s.filePath == "" {
		return
	}
	encoded, err := json.MarshalIndent(s.users, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(s.filePath)
	if dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	// Daily backup rotation (keep up to 7 days)
	today := time.Now().Format("2006-01-02")
	if s.lastBackupAt != today {
		s.lastBackupAt = today
		if existing, err := os.ReadFile(s.filePath); err == nil && len(existing) > 0 {
			bakPath := s.filePath + "." + today + ".bak"
			_ = os.WriteFile(bakPath, existing, 0o644)
			s.pruneBackupsLocked()
		}
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		log.Printf("userdata: failed to write temp file %s: %v", tmp, err)
		return
	}
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if renameErr = os.Rename(tmp, s.filePath); renameErr == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	log.Printf("userdata: failed to replace %s after retries: %v", s.filePath, renameErr)
	s.dirty = true
}

func (s *Store) pruneBackupsLocked() {
	matches, err := filepath.Glob(s.filePath + ".*.bak")
	if err != nil || len(matches) <= 7 {
		return
	}
	for i := 0; i < len(matches)-7; i++ {
		_ = os.Remove(matches[i])
	}
}

func (s *Store) Get(user string) UserPrefs {
	s.mu.RLock()
	defer s.mu.RUnlock()
	key := s.canonKeyLocked(user)
	p, ok := s.users[key]
	if !ok || p == nil {
		return UserPrefs{Favorites: []int{}}
	}
	favCopy := make([]int, len(p.Favorites))
	copy(favCopy, p.Favorites)
	return UserPrefs{Favorites: favCopy}
}

func (s *Store) ToggleFavorite(user string, articleID int) (bool, []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.canonKeyLocked(user)
	p := s.ensureUserLocked(key)

	next := make([]int, 0, len(p.Favorites)+1)
	removed := false
	for _, id := range p.Favorites {
		if id == articleID {
			removed = true
			continue
		}
		next = append(next, id)
	}
	added := !removed
	if added {
		next = append(next, articleID)
	}
	p.Favorites = next
	s.scheduleSaveLocked()

	out := make([]int, len(next))
	copy(out, next)
	return added, out
}

func (s *Store) scheduleSaveLocked() {
	if s.filePath == "" {
		return
	}
	s.dirty = true
	if s.saveTimer == nil {
		s.saveTimer = time.AfterFunc(400*time.Millisecond, s.Flush)
	}
}

// Flush immediately persists pending user preferences to disk (call on graceful shutdown).
func (s *Store) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	if !s.dirty {
		return
	}
	s.dirty = false
	s.saveLocked()
}

func (s *Store) ensureUserLocked(key string) *UserPrefs {
	p, ok := s.users[key]
	if !ok || p == nil {
		p = &UserPrefs{Favorites: []int{}}
		s.users[key] = p
	}
	return p
}
