package search

import (
	"sort"
	"strings"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/wiki"
)

type SearchResult struct {
	Slug    string  `json:"slug"`
	Title   string  `json:"title"`
	Type    string  `json:"type"`
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
}

type Service struct {
	wiki *wiki.Service
}

func NewService(wikiSvc *wiki.Service) *Service {
	return &Service{wiki: wikiSvc}
}

func (s *Service) Search(query string, limit int, cursor string) ([]SearchResult, *string, error) {
	pages, err := s.wiki.GetAllPages()
	if err != nil {
		return nil, nil, err
	}

	queryLower := strings.ToLower(query)
	keywords := strings.Fields(queryLower)

	var scored []SearchResult
	for _, p := range pages {
		titleLower := strings.ToLower(p.Title)
		bodyLower := strings.ToLower(p.Content)
		score := 0.0
		for _, kw := range keywords {
			if strings.Contains(titleLower, kw) {
				score += 10.0
			}
			if strings.Contains(bodyLower, kw) {
				score += 1.0
			}
		}
		if score > 0 {
			snippet := extractSnippet(p.Content, keywords)
			scored = append(scored, SearchResult{
				Slug:    p.Slug,
				Title:   p.Title,
				Type:    p.Type,
				Snippet: snippet,
				Score:   score,
			})
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		return scored[i].Title < scored[j].Title
	})

	start := 0
	if cursor != "" {
		for i, r := range scored {
			if r.Slug == cursor {
				start = i + 1
				break
			}
		}
	}
	end := start + limit
	if end > len(scored) {
		end = len(scored)
	}
	result := scored[start:end]

	var next *string
	if end < len(scored) {
		n := scored[end-1].Slug
		next = &n
	}

	if result == nil {
		result = []SearchResult{}
	}

	return result, next, nil
}

func extractSnippet(content string, keywords []string) string {
	contentLower := strings.ToLower(content)
	bestIdx := -1
	for _, kw := range keywords {
		idx := strings.Index(contentLower, kw)
		if idx >= 0 && (bestIdx < 0 || idx < bestIdx) {
			bestIdx = idx
		}
	}
	if bestIdx < 0 {
		if len(content) > 160 {
			return content[:160] + "..."
		}
		return content
	}
	start := bestIdx - 40
	if start < 0 {
		start = 0
	}
	end := start + 160
	if end > len(content) {
		end = len(content)
	}
	snippet := content[start:end]
	if start > 0 {
		snippet = "..." + snippet
	}
	if end < len(content) {
		snippet = snippet + "..."
	}
	return snippet
}
