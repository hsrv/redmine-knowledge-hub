package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hsrv/redmine-knowledge-hub/internal/model"
	"github.com/hsrv/redmine-knowledge-hub/internal/redmine"
)

type indexItem struct {
	ID              int      `json:"id"`
	Subject         string   `json:"subject"`
	KBType          string   `json:"kbType"`
	ProjectLabel    string   `json:"projectLabel"`
	IsRoutine       bool     `json:"isRoutine"`
	Excerpt         string   `json:"excerpt"`
	AttachmentNames []string `json:"attachmentNames,omitempty"`
	UpdatedOn       string   `json:"updatedOn"`
	URL             string   `json:"url"`
}

type searchResultItem struct {
	ID           int     `json:"id"`
	Subject      string  `json:"subject"`
	KBType       string  `json:"kbType"`
	ProjectLabel string  `json:"projectLabel"`
	IsRoutine    bool    `json:"isRoutine"`
	Author       string  `json:"author"`
	UpdatedOn    string  `json:"updatedOn"`
	URL          string  `json:"url"`
	Snippet      string  `json:"snippet"`
	Score        float64 `json:"score"`
}

// handleIndex serves GET /api/index?includeArchived=0
// Returns a compact catalog (title, excerpt, attachment names, URL — no full bodies/journals)
// so generative AI can semantically select relevant articles in a single fast request without keyword-matching misses.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	includeArchived := r.URL.Query().Get("includeArchived") == "1" || strings.EqualFold(r.URL.Query().Get("includeArchived"), "true")

	board, err := s.buildBoard(r.Context(), s.resolveUser(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	publicBase := strings.TrimRight(s.cfg.Server.PublicURL, "/")
	if publicBase == "" {
		publicBase = "http://localhost:8080"
	}

	items := make([]indexItem, 0, len(board.Articles))
	for _, a := range board.Articles {
		if !includeArchived && a.Archived {
			continue
		}
		var attNames []string
		for _, att := range a.Attachments {
			attNames = append(attNames, att.Filename)
		}
		items = append(items, indexItem{
			ID:              a.ID,
			Subject:         a.Subject,
			KBType:          a.KBType,
			ProjectLabel:    a.ProjectLabel,
			IsRoutine:       a.IsRoutine,
			Excerpt:         a.Excerpt,
			AttachmentNames: attNames,
			UpdatedOn:       a.UpdatedOn.Format("2006-01-02"),
			URL:             fmt.Sprintf("%s/?article=%d", publicBase, a.ID),
		})
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"count": len(items),
		"items": items,
		"note":  "意味的に関連する候補を1〜3件選び、GET /api/articles/{id} で全文を確認してください。回答には必ず url を明記してください。",
	})
}

// handleSearch serves GET /api/search?q=...&limit=10&includeArchived=0&scope=all&kbType=
// Searches across title, full description, comments (journals), attachment filenames, author, project, and #ID.
// Falls back from multi-term AND -> OR match -> fuzzy bigram similarity so partial/synonym queries are not lost.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	includeArchived := r.URL.Query().Get("includeArchived") == "1" || strings.EqualFold(r.URL.Query().Get("includeArchived"), "true")
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	kbType := strings.TrimSpace(r.URL.Query().Get("kbType"))
	limit := 10
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
			if n > 30 {
				n = 30
			}
			limit = n
		}
	}

	board, err := s.buildBoard(r.Context(), s.resolveUser(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	var pool []model.Article
	for _, a := range board.Articles {
		if !includeArchived && a.Archived {
			continue
		}
		if scope == "routine" && !a.IsRoutine {
			continue
		}
		if scope == "knowledge" && a.IsRoutine {
			continue
		}
		if kbType != "" && a.KBType != kbType {
			continue
		}
		pool = append(pool, a)
	}

	publicBase := strings.TrimRight(s.cfg.Server.PublicURL, "/")
	if publicBase == "" {
		publicBase = "http://localhost:8080"
	}

	terms := strings.Fields(strings.ToLower(q))
	var hits []searchResultItem

	if len(terms) == 0 {
		for i, a := range pool {
			if i >= limit {
				break
			}
			hits = append(hits, toSearchResultItem(a, publicBase, a.Excerpt, 1))
		}
	} else {
		var orHits []searchResultItem
		for _, a := range pool {
			subjLower := strings.ToLower(a.Subject)
			descLower := strings.ToLower(a.Description)
			journalText := joinJournalNotes(a.Journals)
			journalLower := strings.ToLower(journalText)
			attNames := joinAttachmentNames(a.Attachments)
			attLower := strings.ToLower(attNames)
			metaLower := strings.ToLower(fmt.Sprintf("#%d %d %s %s %s", a.ID, a.ID, a.Author, a.ProjectLabel, a.KBType))

			matchedTerms := 0
			score := 0.0
			for _, term := range terms {
				inSubj := strings.Contains(subjLower, term)
				inDesc := strings.Contains(descLower, term)
				inJournal := strings.Contains(journalLower, term)
				inAtt := strings.Contains(attLower, term)
				inMeta := strings.Contains(metaLower, term)
				if !inSubj && !inDesc && !inJournal && !inAtt && !inMeta {
					continue
				}
				matchedTerms++
				if term == fmt.Sprintf("#%d", a.ID) || term == strconv.Itoa(a.ID) {
					score += 100
				}
				if inSubj {
					score += 30
				}
				if inDesc {
					score += 15
				}
				if inJournal {
					score += 14
				}
				if inAtt {
					score += 12
				}
				if inMeta {
					score += 8
				}
			}
			if matchedTerms == 0 {
				continue
			}

			snippet := buildMatchedSnippet(a.Description, terms, 220)
			if snippet == "" && journalText != "" {
				if js := buildMatchedSnippet(journalText, terms, 220); js != "" {
					snippet = "コメント: " + js
				}
			}
			if snippet == "" {
				snippet = a.Excerpt
			}

			item := toSearchResultItem(a, publicBase, snippet, score+float64(matchedTerms*20))
			if matchedTerms == len(terms) {
				hits = append(hits, item)
			} else {
				orHits = append(orHits, item)
			}
		}

		if len(hits) == 0 && len(orHits) > 0 {
			hits = orHits
		}

		sort.Slice(hits, func(i, j int) bool {
			if hits[i].Score != hits[j].Score {
				return hits[i].Score > hits[j].Score
			}
			return hits[i].UpdatedOn > hits[j].UpdatedOn
		})

		// Final fallback to fuzzy bigram similarity if neither AND nor OR matched.
		if len(hits) == 0 {
			cands := redmine.FindSimilarCandidates(pool, q, q, nil, limit)
			byID := make(map[int]model.Article, len(pool))
			for _, a := range pool {
				byID[a.ID] = a
			}
			for _, c := range cands {
				if a, ok := byID[c.ID]; ok {
					hits = append(hits, toSearchResultItem(a, publicBase, a.Excerpt, c.Score*10))
				}
			}
		}

		if len(hits) > limit {
			hits = hits[:limit]
		}
	}

	if hits == nil {
		hits = []searchResultItem{}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"query":   q,
		"count":   len(hits),
		"results": hits,
		"note":    "回答時は必ず該当記事の url を出典リンクとして明記してください。詳細本文が必要な記事は GET /api/articles/{id} で取得してください。",
	})
}

func joinJournalNotes(journals []model.Journal) string {
	if len(journals) == 0 {
		return ""
	}
	parts := make([]string, 0, len(journals))
	for _, j := range journals {
		if n := strings.TrimSpace(j.Notes); n != "" {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, " / ")
}

func joinAttachmentNames(atts []model.Attachment) string {
	if len(atts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(atts))
	for _, att := range atts {
		parts = append(parts, att.Filename)
	}
	return strings.Join(parts, " ")
}

func toSearchResultItem(a model.Article, publicBase, snippet string, score float64) searchResultItem {
	return searchResultItem{
		ID:           a.ID,
		Subject:      a.Subject,
		KBType:       a.KBType,
		ProjectLabel: a.ProjectLabel,
		IsRoutine:    a.IsRoutine,
		Author:       a.Author,
		UpdatedOn:    a.UpdatedOn.Format("2006-01-02"),
		URL:          fmt.Sprintf("%s/?article=%d", publicBase, a.ID),
		Snippet:      snippet,
		Score:        score,
	}
}

func buildMatchedSnippet(desc string, lowerTerms []string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.ReplaceAll(desc, "\r\n", "\n")), " ")
	if clean == "" {
		return ""
	}
	lowerClean := strings.ToLower(clean)
	matchByte := -1
	for _, t := range lowerTerms {
		if idx := strings.Index(lowerClean, t); idx >= 0 {
			matchByte = idx
			break
		}
	}
	if matchByte < 0 {
		return ""
	}
	matchRune := utf8.RuneCountInString(lowerClean[:matchByte])
	runes := []rune(clean)
	start := matchRune - 45
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
	}
	prefix := ""
	if start > 0 {
		prefix = "…"
	}
	suffix := ""
	if end < len(runes) {
		suffix = "…"
	}
	return prefix + string(runes[start:end]) + suffix
}
