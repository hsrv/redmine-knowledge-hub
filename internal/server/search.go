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
	Excerpt         string   `json:"excerpt,omitempty"`
	AttachmentNames []string `json:"attachmentNames,omitempty"`
	UpdatedOn       string   `json:"updatedOn"`
	URL             string   `json:"url"`
}

type searchDoc struct {
	idStr        string
	hashIDStr    string
	subjLower    string
	descLower    string
	journalText  string
	journalLower string
	attLower     string
	metaLower    string
}

func buildSearchDocs(articles []model.Article) []searchDoc {
	docs := make([]searchDoc, len(articles))
	for i, a := range articles {
		idStr := strconv.Itoa(a.ID)
		journalText := joinJournalNotes(a.Journals)
		attNames := joinAttachmentNames(a.Attachments)
		docs[i] = searchDoc{
			idStr:        idStr,
			hashIDStr:    "#" + idStr,
			subjLower:    strings.ToLower(a.Subject),
			descLower:    strings.ToLower(a.Description),
			journalText:  journalText,
			journalLower: strings.ToLower(journalText),
			attLower:     strings.ToLower(attNames),
			metaLower:    strings.ToLower("#" + idStr + " " + idStr + " " + a.Author + " " + a.ProjectLabel + " " + a.KBType),
		}
	}
	return docs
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
	compact := r.URL.Query().Get("compact") == "1" || strings.EqualFold(r.URL.Query().Get("compact"), "true")

	board, err := s.getBaseBoard(r.Context())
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
		item := indexItem{
			ID:           a.ID,
			Subject:      a.Subject,
			KBType:       a.KBType,
			ProjectLabel: a.ProjectLabel,
			IsRoutine:    a.IsRoutine,
			UpdatedOn:    a.UpdatedOn.Format("2006-01-02"),
			URL:          fmt.Sprintf("%s/?article=%d", publicBase, a.ID),
		}
		if !compact {
			var attNames []string
			for _, att := range a.Attachments {
				attNames = append(attNames, att.Filename)
			}
			item.Excerpt = a.Excerpt
			item.AttachmentNames = attNames
		}
		items = append(items, item)
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"count": len(items),
		"items": items,
		"note":  "関連する記事のタイトルと url を簡潔に回答してください（詳細要約を求められた場合のみ GET /api/articles/{id} を取得）。",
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

	board, docs, err := s.getBaseBoardAndSearchDocs(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	type poolEntry struct {
		art model.Article
		doc searchDoc
	}
	pool := make([]poolEntry, 0, len(board.Articles))
	for i, a := range board.Articles {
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
		pool = append(pool, poolEntry{art: a, doc: docs[i]})
	}

	publicBase := strings.TrimRight(s.cfg.Server.PublicURL, "/")
	if publicBase == "" {
		publicBase = "http://localhost:8080"
	}

	terms := strings.Fields(strings.ToLower(q))
	var hits []searchResultItem

	if len(terms) == 0 {
		for i, pe := range pool {
			if i >= limit {
				break
			}
			hits = append(hits, toSearchResultItem(pe.art, publicBase, pe.art.Excerpt, 1))
		}
	} else {
		type scoredHit struct {
			pe    poolEntry
			score float64
		}
		var andScored, orScored []scoredHit
		for _, pe := range pool {
			d := pe.doc
			matchedTerms := 0
			score := 0.0
			for _, term := range terms {
				inSubj := strings.Contains(d.subjLower, term)
				inDesc := strings.Contains(d.descLower, term)
				inJournal := strings.Contains(d.journalLower, term)
				inAtt := strings.Contains(d.attLower, term)
				inMeta := strings.Contains(d.metaLower, term)
				if !inSubj && !inDesc && !inJournal && !inAtt && !inMeta {
					continue
				}
				matchedTerms++
				if term == d.hashIDStr || term == d.idStr {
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
			sh := scoredHit{pe: pe, score: score + float64(matchedTerms*20)}
			if matchedTerms == len(terms) {
				andScored = append(andScored, sh)
			} else {
				orScored = append(orScored, sh)
			}
		}

		chosen := andScored
		if len(chosen) == 0 && len(orScored) > 0 {
			chosen = orScored
		}

		sort.Slice(chosen, func(i, j int) bool {
			if chosen[i].score != chosen[j].score {
				return chosen[i].score > chosen[j].score
			}
			return chosen[i].pe.art.UpdatedOn.After(chosen[j].pe.art.UpdatedOn)
		})
		if len(chosen) > limit {
			chosen = chosen[:limit]
		}
		// Extract snippets ONLY for the top `limit` winners instead of all matched articles.
		for _, sh := range chosen {
			a := sh.pe.art
			snippet := buildMatchedSnippet(a.Description, terms, 220)
			if snippet == "" && sh.pe.doc.journalText != "" {
				if js := buildMatchedSnippet(sh.pe.doc.journalText, terms, 220); js != "" {
					snippet = "コメント: " + js
				}
			}
			if snippet == "" {
				snippet = a.Excerpt
			}
			hits = append(hits, toSearchResultItem(a, publicBase, snippet, sh.score))
		}

		// Final fallback to fuzzy bigram similarity if neither AND nor OR matched.
		if len(hits) == 0 {
			plainPool := make([]model.Article, len(pool))
			for i, pe := range pool {
				plainPool[i] = pe.art
			}
			cands := redmine.FindSimilarCandidates(plainPool, q, q, nil, limit)
			byID := make(map[int]model.Article, len(plainPool))
			for _, a := range plainPool {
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
