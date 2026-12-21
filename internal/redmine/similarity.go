package redmine

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

// FindSimilarCandidates performs fast, zero-AI-credit primary duplicate detection
// across all configured projects (excluding archived articles).
func FindSimilarCandidates(articles []model.Article, subject, description string, tags []string, limit int) []model.SimilarCandidate {
	if limit <= 0 {
		limit = 8
	}
	queryTitle := normalizeText(subject)
	queryBody := normalizeText(description)
	queryTags := toLowerSet(tags)

	if queryTitle == "" && queryBody == "" && len(queryTags) == 0 {
		return nil
	}

	qTitleBigrams := charBigrams(queryTitle)
	qFullBigrams := charBigrams(queryTitle + " " + queryBody)
	qTokens := wordTokens(queryTitle + " " + queryBody)

	var candidates []model.SimilarCandidate
	for _, art := range articles {
		if art.Archived {
			continue
		}
		artTitle := normalizeText(art.Subject)
		artBody := normalizeText(art.Description)
		artTags := toLowerSet(art.Tags)

		var score float64
		var reasons []string

		// 1. Title bigram similarity (highest weight)
		if len(qTitleBigrams) > 0 && artTitle != "" {
			tSim := jaccardSet(qTitleBigrams, charBigrams(artTitle))
			if strings.Contains(artTitle, queryTitle) || (len([]rune(artTitle)) >= 3 && strings.Contains(queryTitle, artTitle)) {
				tSim = math.Max(tSim, 0.72)
			}
			if tSim >= 0.15 {
				score += tSim * 0.55
				reasons = append(reasons, fmt.Sprintf("タイトル類似度 %.0f%%", tSim*100))
			}
		}

		// 2. Tag overlap
		if len(queryTags) > 0 && len(artTags) > 0 {
			var matched []string
			for t := range queryTags {
				if artTags[t] {
					matched = append(matched, t)
				}
			}
			if len(matched) > 0 {
				sort.Strings(matched)
				tagRatio := float64(len(matched)) / float64(len(queryTags))
				score += math.Min(0.25, tagRatio*0.25)
				reasons = append(reasons, "共通タグ: "+strings.Join(matched, ", "))
			}
		}

		// 3. Token & full-text bigram overlap (catches Japanese/English domain keywords)
		artTokens := wordTokens(artTitle + " " + artBody)
		if len(qTokens) > 0 && len(artTokens) > 0 {
			var matchedWords []string
			for w := range qTokens {
				if artTokens[w] {
					matchedWords = append(matchedWords, w)
				}
			}
			if len(matchedWords) > 0 {
				sort.Strings(matchedWords)
				tokSim := float64(len(matchedWords)) / float64(len(qTokens))
				score += math.Min(0.20, tokSim*0.20)
				if len(matchedWords) > 4 {
					matchedWords = matchedWords[:4]
				}
				reasons = append(reasons, "一致キーワード: "+strings.Join(matchedWords, ", "))
			}
		}

		if len(qFullBigrams) > 0 {
			bSim := jaccardSet(qFullBigrams, charBigrams(artTitle+" "+artBody))
			if bSim >= 0.08 {
				score += bSim * 0.25
			}
		}

		if score >= 0.12 {
			if score > 1.0 {
				score = 1.0
			}
			if len(reasons) == 0 {
				reasons = append(reasons, "本文表現の類似")
			}
			candidates = append(candidates, model.SimilarCandidate{
				ID:           art.ID,
				ProjectID:    art.ProjectID,
				ProjectBadge: art.ProjectBadge,
				KBType:       art.KBType,
				Emoji:        art.Emoji,
				Subject:      art.Subject,
				Tags:         art.Tags,
				Excerpt:      art.Excerpt,
				Score:        math.Round(score*100) / 100,
				Reasons:      reasons,
				RedmineURL:   art.RedmineURL,
			})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].ID > candidates[j].ID
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}

func normalizeText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

func charBigrams(s string) map[string]bool {
	s = strings.ReplaceAll(s, " ", "")
	runes := []rune(s)
	out := make(map[string]bool)
	if len(runes) == 1 {
		out[string(runes)] = true
		return out
	}
	for i := 0; i < len(runes)-1; i++ {
		out[string(runes[i:i+2])] = true
	}
	return out
}

func wordTokens(s string) map[string]bool {
	parts := strings.Fields(s)
	out := make(map[string]bool)
	for _, p := range parts {
		if len([]rune(p)) >= 2 {
			out[p] = true
		}
	}
	return out
}

func toLowerSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, it := range items {
		t := strings.ToLower(strings.TrimSpace(it))
		if t != "" {
			out[t] = true
		}
	}
	return out
}

func jaccardSet(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}
