package reactions

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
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
	resolveUser  func(string) string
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

// SetUserResolver sets a canonical user-key resolver (e.g. from redmine.user_login_map)
// so reactions stay unified across login/domain migrations.
func (s *Store) SetUserResolver(fn func(string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveUser = fn
}

func (s *Store) canonUserLocked(user string) string {
	u := strings.ToLower(strings.TrimSpace(user))
	if u == "" {
		return "guest"
	}
	if s.resolveUser != nil {
		if r := strings.TrimSpace(s.resolveUser(u)); r != "" {
			return r
		}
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
	log.Printf("reactions: corrupted JSON in %s (saved copy to %s); attempting .bak recovery", s.filePath, corruptPath)
	matches, _ := filepath.Glob(s.filePath + ".*.bak")
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))
	for _, bak := range matches {
		if bakRaw, err := os.ReadFile(bak); err == nil && s.parseIntoMemory(bakRaw) {
			log.Printf("reactions: recovered state from backup %s", bak)
			return
		}
	}
	log.Printf("reactions: no valid backup found for %s; starting empty", s.filePath)
}

func (s *Store) parseIntoMemory(raw []byte) bool {
	var disk map[string]model.Reactions
	if err := json.Unmarshal(raw, &disk); err != nil {
		return false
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
	return true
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
	s.dirty = true
}

func cloneReactions(r model.Reactions) model.Reactions {
	cp := model.Reactions{
		HelpfulCount: r.HelpfulCount,
		Daily:        make(map[string]string, len(r.Daily)),
	}
	for k, v := range r.Daily {
		cp.Daily[k] = v
	}
	if len(r.History) > 0 {
		cp.History = make(map[string][]string, len(r.History))
		for k, days := range r.History {
			dup := make([]string, len(days))
			copy(dup, days)
			cp.History[k] = dup
		}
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
	today := now.Format("2006-01-02")

	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.canonUserLocked(user)

	cur, ok := s.data[articleID]
	if !ok {
		cur = model.Reactions{Daily: map[string]string{}, History: map[string][]string{}}
	} else {
		cur = cloneReactions(cur)
		if cur.Daily == nil {
			cur.Daily = map[string]string{}
		}
		if cur.History == nil {
			cur.History = map[string][]string{}
		}
	}

	// Backfill History from legacy Daily entry if not yet migrated.
	hist := cur.History[u]
	if len(hist) == 0 && cur.Daily[u] != "" {
		hist = []string{cur.Daily[u]}
	}

	added := false
	if cur.Daily[u] == today {
		// Undo today's click while preserving earlier days' history.
		remaining := make([]string, 0, len(hist))
		for _, d := range hist {
			if d != today {
				remaining = append(remaining, d)
			}
		}
		if len(remaining) > 0 {
			cur.History[u] = remaining
			cur.Daily[u] = remaining[len(remaining)-1]
		} else {
			delete(cur.History, u)
			delete(cur.Daily, u)
		}
		if cur.HelpfulCount > 0 {
			cur.HelpfulCount--
		}
		added = false
	} else {
		hasToday := false
		for _, d := range hist {
			if d == today {
				hasToday = true
				break
			}
		}
		if !hasToday {
			hist = append(hist, today)
		}
		cur.History[u] = hist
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
