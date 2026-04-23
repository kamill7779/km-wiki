package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/llm"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/search"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/wiki"
)

type ChatRequest struct {
	Message        string `json:"message"`
	ConversationID string `json:"conversationId,omitempty"`
	MaxPages       int    `json:"maxPages,omitempty"`
}

type Reference struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

type ChatResponse struct {
	Answer     string      `json:"answer"`
	References []Reference `json:"references"`
}

type Service struct {
	wiki   *wiki.Service
	search *search.Service
	llm    func() llm.Client
}

func NewService(wikiSvc *wiki.Service, searchSvc *search.Service, llmFn func() llm.Client) *Service {
	return &Service{
		wiki:   wikiSvc,
		search: searchSvc,
		llm:    llmFn,
	}
}

func (s *Service) Ask(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	maxPages := req.MaxPages
	if maxPages <= 0 {
		maxPages = 6
	}
	if maxPages > 10 {
		maxPages = 10
	}

	// Search for relevant pages
	results, _, err := s.search.Search(req.Message, maxPages, "")
	if err != nil {
		return nil, err
	}

	// Load full pages
	var pages []wiki.Page
	var refs []Reference
	for _, r := range results {
		page, err := s.wiki.GetPage(r.Slug)
		if err != nil {
			continue
		}
		pages = append(pages, *page)
		refs = append(refs, Reference{Slug: r.Slug, Title: r.Title})
	}

	// Read special docs
	indexContent := s.wiki.ReadSpecialDocContent("index")
	overviewContent := s.wiki.ReadSpecialDocContent("overview")

	client := s.llm()
	if client != nil {
		return s.llmChat(ctx, client, req.Message, pages, indexContent, overviewContent, refs)
	}
	return s.fallbackChat(req.Message, pages, refs)
}

func (s *Service) fallbackChat(message string, pages []wiki.Page, refs []Reference) (*ChatResponse, error) {
	if len(pages) == 0 {
		return &ChatResponse{
			Answer:     "No relevant wiki pages found for your query. Try uploading and ingesting some source materials first.",
			References: []Reference{},
		}, nil
	}

	var b strings.Builder
	b.WriteString("Based on the wiki, here are the most relevant findings:\n\n")
	for _, p := range pages {
		summary := p.Summary
		if summary == "" {
			if len(p.Content) > 200 {
				summary = p.Content[:200] + "..."
			} else {
				summary = p.Content
			}
		}
		b.WriteString(fmt.Sprintf("**%s**: %s\n\n", p.Title, summary))
	}

	if refs == nil {
		refs = []Reference{}
	}

	return &ChatResponse{
		Answer:     b.String(),
		References: refs,
	}, nil
}

func (s *Service) llmChat(ctx context.Context, client llm.Client, message string, pages []wiki.Page, indexContent string, overviewContent string, refs []Reference) (*ChatResponse, error) {
	var contextBuilder strings.Builder
	contextBuilder.WriteString("## Wiki Index\n")
	contextBuilder.WriteString(indexContent)
	contextBuilder.WriteString("\n\n## Wiki Overview\n")
	contextBuilder.WriteString(overviewContent)
	contextBuilder.WriteString("\n\n## Relevant Pages\n")
	for _, p := range pages {
		contextBuilder.WriteString(fmt.Sprintf("\n### %s (slug: %s)\n", p.Title, p.Slug))
		content := p.Content
		if len(content) > 3000 {
			content = content[:3000] + "\n... (truncated)"
		}
		contextBuilder.WriteString(content)
	}

	systemPrompt := "You are a wiki assistant. Answer questions ONLY based on the provided wiki content. If the wiki doesn't contain enough information, say so clearly. Always reference specific pages when possible."

	userPrompt := fmt.Sprintf("Wiki Context:\n%s\n\nUser Question: %s", contextBuilder.String(), message)

	answer, err := client.Complete(ctx, []llm.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	})
	if err != nil {
		// Fall back to deterministic response on LLM failure
		return s.fallbackChat(message, pages, refs)
	}

	if refs == nil {
		refs = []Reference{}
	}

	return &ChatResponse{
		Answer:     answer,
		References: refs,
	}, nil
}
