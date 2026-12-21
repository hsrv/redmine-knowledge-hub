package reactions

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

// Store persists per-article "役に立った" reactions locally in reactions.json,
// keeping Redmine tickets clean (no custom field required, no updated_on/history pollution).
type Store struct {
	mu           sync.RWMutex
	filePath     string
	lastBackupAt string
	data         map[int]model.Reactions
	dirty        bool
	saveTimer    *time.Timer
}

func NewStore(filePath string) *Store {
	s := &Store{
		filePath: filePath,
		data:     make(map[int]model.Reactions),
	}
	if filePath != "" {
		s.load()
	}
	return s
}

func (s *Store) load() {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		return
	}
	var disk map[string]model.Reactions
	if err := json.Unmarshal(raw, &disk); err != nil {
		return
	}
	for k, v := range disk {
		id, err := strconv.Atoi(k)
		if err != nil || id <= 0 {
			continue
		}
		if v.Daily == nil {
			v.Daily = map[string]string{}
		}
		if v.HelpfulCount < len(v.Daily) {
			v.HelpfulCount = len(v.Daily)
		}
		s.data[id] = v
	}
}

func (s *Store) saveLocked() {
	if s.filePath == "" {
		return
	}
	disk := make(map[string]model.Reactions, len(s.data))
	for id, v := range s.data {
		disk[strconv.Itoa(id)] = v
	}
	encoded, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(s.filePath)
	if dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	today := time.Now().Format("2006-01-02")
	if s.lastBackupAt != today {
		s.lastBackupAt = today
		if existing, err := os.ReadFile(s.filePath); err == nil && len(existing) > 0 {
			_ = os.WriteFile(s.filePath+"."+today+".bak", existing, 0o644)
			if matches, err := filepath.Glob(s.filePath + ".*.bak"); err == nil && len(matches) > 7 {
				for i := 0; i < len(matches)-7; i++ {
					_ = os.Remove(matches[i])
				}
			}
		}
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		log.Printf("reactions: failed to write temp file %s: %v", tmp, err)
		return
	}
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if renameErr = os.Rename(tmp, s.filePath); renameErr == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	log.Printf("reactions: failed to replace %s after retries: %v", s.filePath, renameErr)
}

func cloneReactions(r model.Reactions) model.Reactions {
	cp := model.Reactions{
		HelpfulCount: r.HelpfulCount,
		Daily:        make(map[string]string, len(r.Daily)),
	}
	for k, v := range r.Daily {
		cp.Daily[k] = v
	}
	return cp
}

// SeedIfMissing imports initial reactions (e.g. demo data or legacy Redmine CF) for articles not yet in store.
func (s *Store) SeedIfMissing(id int, initial model.Reactions) {
	if id <= 0 {
		return
	}
	if initial.HelpfulCount < 0 {
		initial.HelpfulCount = 0
	}
	if initial.HelpfulCount < len(initial.Daily) {
		initial.HelpfulCount = len(initial.Daily)
	}
	if initial.HelpfulCount == 0 && len(initial.Daily) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.data[id]; !exists {
		s.data[id] = cloneReactions(initial)
	}
}

// Get returns a copy of stored reactions for articleID, or empty reactions if none exist.
func (s *Store) Get(articleID int) (model.Reactions, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.data[articleID]
	if !ok {
		return model.Reactions{Daily: map[string]string{}}, false
	}
	return cloneReactions(r), true
}

// Snapshot returns a copy of all stored reactions.
func (s *Store) Snapshot() map[int]model.Reactions {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[int]model.Reactions, len(s.data))
	for id, r := range s.data {
		out[id] = cloneReactions(r)
	}
	return out
}

// Toggle records or cancels today's "役に立った" reaction for (articleID, user).
// Users can click again on a new day, and undo an accidental click on the same day.
func (s *Store) Toggle(articleID int, user string, now time.Time) (bool, model.Reactions) {
	u := strings.ToLower(strings.TrimSpace(user))
	if u == "" {
		u = "guest"
	}
	today := now.Format("2006-01-02")

	s.mu.Lock()
	defer s.mu.Unlock()

	cur, ok := s.data[articleID]
	if !ok {
		cur = model.Reactions{Daily: map[string]string{}}
	} else {
		cur = cloneReactions(cur)
	}

	added := false
	if cur.Daily[u] == today {
		delete(cur.Daily, u)
		if cur.HelpfulCount > 0 {
			cur.HelpfulCount--
		}
		added = false
	} else {
		cur.Daily[u] = today
		cur.HelpfulCount++
		added = true
	}

	s.data[articleID] = cur
	s.scheduleSaveLocked()
	return added, cloneReactions(cur)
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

// Flush immediately persists pending reactions to disk (call on graceful shutdown).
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
