package views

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
)

// Counter tracks per-article view counts and notified PV milestones (e.g., 100, 500, 1000)
// in memory with optional lightweight JSON file persistence.
type Counter struct {
	mu           sync.RWMutex
	filePath     string
	lastBackupAt string
	counts       map[int]int
	milestones   map[int]int       // articleID -> highest notified milestone (e.g. 100)
	monthly        map[string]int         // "YYYY-MM" -> total recorded views in that month
	articleMonthly map[string]map[int]int // "YYYY-MM" -> articleID -> recorded views
	daily          map[string]int         // "YYYY-MM-DD" -> total recorded views on that day
	seenDay      map[string]string // "articleID:user" -> "YYYY-MM-DD"
	dirty        bool
	saveTimer    *time.Timer
}

var viewMilestones = []int{100, 500, 1000}

type diskState struct {
	Counts         map[string]int            `json:"counts"`
	Milestones     map[string]int            `json:"milestones,omitempty"`
	Monthly        map[string]int            `json:"monthly,omitempty"`
	ArticleMonthly map[string]map[string]int `json:"articleMonthly,omitempty"`
	Daily          map[string]int            `json:"daily,omitempty"`
}

func NewCounter(filePath string, initial map[int]int) *Counter {
	c := &Counter{
		filePath:       filePath,
		counts:         make(map[int]int),
		milestones:     make(map[int]int),
		monthly:        make(map[string]int),
		articleMonthly: make(map[string]map[int]int),
		daily:          make(map[string]int),
		seenDay:        make(map[string]string),
	}
	for id, cnt := range initial {
		c.counts[id] = cnt
		// Mark already-reached milestones as notified for initial seeded demo counts.
		for _, m := range viewMilestones {
			if cnt >= m {
				c.milestones[id] = m
			}
		}
	}
	if filePath != "" {
		c.load()
	}
	return c
}

func (c *Counter) load() {
	raw, err := os.ReadFile(c.filePath)
	if err != nil {
		return
	}
	if c.parseIntoMemory(raw) {
		return
	}
	// Corrupted JSON: preserve the broken file and auto-recover from the newest valid .bak.
	corruptPath := c.filePath + ".corrupt." + time.Now().Format("20060102-150405")
	_ = os.WriteFile(corruptPath, raw, 0o644)
	log.Printf("views: corrupted JSON in %s (saved copy to %s); attempting .bak recovery", c.filePath, corruptPath)
	matches, _ := filepath.Glob(c.filePath + ".*.bak")
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))
	for _, bak := range matches {
		if bakRaw, err := os.ReadFile(bak); err == nil && c.parseIntoMemory(bakRaw) {
			log.Printf("views: recovered state from backup %s", bak)
			return
		}
	}
	log.Printf("views: no valid backup found for %s; starting empty", c.filePath)
}

func (c *Counter) parseIntoMemory(raw []byte) bool {
	// Support both new {counts, milestones} format and legacy flat {"1001": 42} format.
	var st diskState
	if err := json.Unmarshal(raw, &st); err == nil && st.Counts != nil {
		for k, v := range st.Counts {
			if id, err := strconv.Atoi(k); err == nil && v >= 0 {
				c.counts[id] = v
			}
		}
		for k, v := range st.Milestones {
			if id, err := strconv.Atoi(k); err == nil && v > 0 {
				c.milestones[id] = v
			}
		}
		for ym, v := range st.Monthly {
			if len(ym) == 7 && v >= 0 {
				c.monthly[ym] = v
			}
		}
		for ym, artMap := range st.ArticleMonthly {
			if len(ym) != 7 || len(artMap) == 0 {
				continue
			}
			dst := make(map[int]int, len(artMap))
			for k, v := range artMap {
				if id, err := strconv.Atoi(k); err == nil && id > 0 && v >= 0 {
					dst[id] = v
				}
			}
			if len(dst) > 0 {
				c.articleMonthly[ym] = dst
			}
		}
		for day, v := range st.Daily {
			if len(day) == 10 && v >= 0 {
				c.daily[day] = v
			}
		}
		return true
	}
	var legacy map[string]int
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return false
	}
	for k, v := range legacy {
		if id, err := strconv.Atoi(k); err == nil && v >= 0 {
			c.counts[id] = v
		}
	}
	return true
}

func (c *Counter) saveLocked() {
	if c.filePath == "" {
		return
	}
	st := diskState{
		Counts:         make(map[string]int, len(c.counts)),
		Milestones:     make(map[string]int, len(c.milestones)),
		Monthly:        make(map[string]int, len(c.monthly)),
		ArticleMonthly: make(map[string]map[string]int, len(c.articleMonthly)),
		Daily:          make(map[string]int, len(c.daily)),
	}
	for id, v := range c.counts {
		st.Counts[strconv.Itoa(id)] = v
	}
	for id, v := range c.milestones {
		st.Milestones[strconv.Itoa(id)] = v
	}
	for ym, v := range c.monthly {
		st.Monthly[ym] = v
	}
	for ym, artMap := range c.articleMonthly {
		if len(artMap) == 0 {
			continue
		}
		m := make(map[string]int, len(artMap))
		for id, v := range artMap {
			m[strconv.Itoa(id)] = v
		}
		st.ArticleMonthly[ym] = m
	}
	cutoffDay := time.Now().AddDate(0, 0, -45).Format("2006-01-02")
	for day, v := range c.daily {
		if day >= cutoffDay {
			st.Daily[day] = v
		}
	}
	encoded, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(c.filePath)
	if dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	today := time.Now().Format("2006-01-02")
	if c.lastBackupAt != today {
		c.lastBackupAt = today
		if existing, err := os.ReadFile(c.filePath); err == nil && len(existing) > 0 {
			_ = os.WriteFile(c.filePath+"."+today+".bak", existing, 0o644)
			if matches, err := filepath.Glob(c.filePath + ".*.bak"); err == nil && len(matches) > 7 {
				for i := 0; i < len(matches)-7; i++ {
					_ = os.Remove(matches[i])
				}
			}
		}
	}
	tmp := c.filePath + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		log.Printf("views: failed to write temp file %s: %v", tmp, err)
		return
	}
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if renameErr = os.Rename(tmp, c.filePath); renameErr == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	log.Printf("views: failed to replace %s after retries: %v", c.filePath, renameErr)
	c.dirty = true
}

// Record increments the view count for articleID at most once per (user, day).
// It returns (newCount, reachedMilestone) where reachedMilestone is non-zero (e.g. 100)
// only on the exact transition when a new milestone is crossed for the first time.
func (c *Counter) Record(articleID int, user string, now time.Time) (int, int) {
	if articleID <= 0 {
		return 0, 0
	}
	today := now.Format("2006-01-02")
	monthKey := now.Format("2006-01")
	key := strconv.Itoa(articleID) + ":" + strings.ToLower(strings.TrimSpace(user))

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seenDay) > 2000 {
		for k, d := range c.seenDay {
			if d != today {
				delete(c.seenDay, k)
			}
		}
	}
	reached := 0
	if c.seenDay[key] != today {
		c.seenDay[key] = today
		c.counts[articleID]++
		c.monthly[monthKey]++
		if c.articleMonthly[monthKey] == nil {
			c.articleMonthly[monthKey] = make(map[int]int)
		}
		c.articleMonthly[monthKey][articleID]++
		c.daily[today]++
		cnt := c.counts[articleID]
		prev := c.milestones[articleID]
		for _, m := range viewMilestones {
			if cnt >= m && m > prev {
				reached = m
				c.milestones[articleID] = m
			}
		}
		c.scheduleSaveLocked()
	}
	return c.counts[articleID], reached
}

func (c *Counter) scheduleSaveLocked() {
	if c.filePath == "" {
		return
	}
	c.dirty = true
	if c.saveTimer == nil {
		c.saveTimer = time.AfterFunc(400*time.Millisecond, c.Flush)
	}
}

// Flush immediately persists pending view counts to disk (call on graceful shutdown).
func (c *Counter) Flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.saveTimer != nil {
		c.saveTimer.Stop()
		c.saveTimer = nil
	}
	if !c.dirty {
		return
	}
	c.dirty = false
	c.saveLocked()
}

// Get returns the current view count for an article.
func (c *Counter) Get(articleID int) int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.counts[articleID]
}

// Snapshot returns a copy of all view counts.
func (c *Counter) Snapshot() map[int]int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[int]int, len(c.counts))
	for k, v := range c.counts {
		out[k] = v
	}
	return out
}

// MonthlySnapshot returns a copy of per-month recorded view counts ("YYYY-MM" -> views).
func (c *Counter) MonthlySnapshot() map[string]int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]int, len(c.monthly))
	for k, v := range c.monthly {
		out[k] = v
	}
	return out
}

// RecentDaysTotal returns total recorded views over the last `days` calendar days (inclusive of today).
// Falls back to the current month's total if legacy views.json lacks daily breakdown.
func (c *Counter) RecentDaysTotal(now time.Time, days int) int {
	if days <= 0 {
		days = 30
	}
	cutoff := now.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.daily) == 0 {
		return c.monthly[now.Format("2006-01")]
	}
	sum := 0
	for day, v := range c.daily {
		if day >= cutoff {
			sum += v
		}
	}
	return sum
}
