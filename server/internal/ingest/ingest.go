package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/jobs"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/llm"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/sources"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/storage"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/wiki"
)

// WikiPatch is the structured patch that LLM returns.
type WikiPatch struct {
	Pages            []PatchPage `json:"pages"`
	IndexMarkdown    string      `json:"indexMarkdown"`
	OverviewMarkdown string      `json:"overviewMarkdown"`
	LogEntryMarkdown string      `json:"logEntryMarkdown"`
}

type PatchPage struct {
	Op           string   `json:"op"`
	Slug         string   `json:"slug"`
	Title        string   `json:"title"`
	Type         string   `json:"type"`
	BodyMarkdown string   `json:"bodyMarkdown"`
	Sources      []string `json:"sources"`
	Related      []string `json:"related"`
}

type Service struct {
	store   *storage.Store
	sources *sources.Service
	wiki    *wiki.Service
	jobs    *jobs.Service
	llm     func() llm.Client
}

type ingestPlan struct {
	fallback bool
	patch    *WikiPatch
	warnings []string
}

type ingestOutcome struct {
	files    map[string]string
	result   *jobs.JobResult
	warnings []string
}

func NewService(store *storage.Store, srcSvc *sources.Service, wikiSvc *wiki.Service, jobSvc *jobs.Service, llmFn func() llm.Client) *Service {
	return &Service{
		store:   store,
		sources: srcSvc,
		wiki:    wikiSvc,
		jobs:    jobSvc,
		llm:     llmFn,
	}
}

func (s *Service) Run(ctx context.Context, sourceID string) (string, error) {
	var (
		src *sources.SourceMeta
		job *jobs.Job
		err error
	)
	err = s.jobs.WithLock(func() error {
		src, err = s.sources.Get(sourceID)
		if err != nil {
			return fmt.Errorf("not found: %s", sourceID)
		}
		job, err = s.jobs.CreateIngestJobLocked(sourceID)
		return err
	})
	if err != nil {
		return "", err
	}

	if err := s.updateSourceState(src, "running", job.ID); err != nil {
		if failErr := s.jobs.SetFailed(job.ID, &jobs.JobError{
			Code:    "KM_JOB_FAILED",
			Message: fmt.Sprintf("failed to persist source running state: %v", err),
		}); failErr != nil {
			return "", failErr
		}
		return "", err
	}

	// Determine path: LLM or fallback
	client := s.llm()
	plan := &ingestPlan{fallback: true}
	var runErr error
	if client != nil {
		plan, runErr = s.planLLMIngest(ctx, client, src)
	}

	if runErr != nil {
		if err := s.persistFailedState(job, src, runErr); err != nil {
			return "", err
		}
		return job.ID, nil
	}

	err = s.store.WithWikiMutationLock(func() error {
		var outcome *ingestOutcome
		if plan.fallback {
			outcome, err = s.buildFallbackOutcomeLocked(src)
		} else {
			outcome, err = s.buildPatchOutcomeLocked(plan.patch, src)
		}
		if err != nil {
			return err
		}
		outcome.warnings = append(append([]string{}, plan.warnings...), outcome.warnings...)
		return s.commitIngestSuccessLocked(job, src, outcome)
	})
	if err != nil {
		if persistErr := s.persistFailedState(job, src, err); persistErr != nil {
			return "", persistErr
		}
		return job.ID, nil
	}
	return job.ID, nil
}

func (s *Service) buildFallbackOutcomeLocked(src *sources.SourceMeta) (*ingestOutcome, error) {
	content, err := s.store.ReadText(path.Join("raw", "sources", src.ID, "original.md"))
	if err != nil {
		return nil, err
	}

	slug := titleToSlug(src.Title)
	if storage.ValidateSlug(slug) != nil {
		slug = "source-page"
	}

	now := time.Now().Format("2006-01-02")
	excerpt := content
	if len(excerpt) > 2000 {
		excerpt = excerpt[:2000] + "\n\n... (truncated)"
	}

	body := fmt.Sprintf("# %s\n\n## Source Excerpt\n\n%s", src.Title, excerpt)

	meta := wiki.PageMeta{
		Type:    "source",
		Title:   src.Title,
		Created: now,
		Updated: now,
		Sources: []string{src.ID},
		Tags:    []string{},
		Related: []string{},
	}

	pages, err := s.wiki.GetAllPagesLocked()
	if err != nil {
		return nil, err
	}
	pageView, pageContent, err := s.wiki.PreparePageUpsert(slug, meta, body)
	if err != nil {
		return nil, err
	}
	pages = upsertPage(pages, pageView)

	indexContent, err := s.readSpecialDocForMutation("index", "# Wiki Index\n")
	if err != nil {
		return nil, err
	}
	logContent, err := s.readSpecialDocForMutation("log", "# Wiki Log\n")
	if err != nil {
		return nil, err
	}

	return &ingestOutcome{
		files: map[string]string{
			path.Join("wiki", "pages", slug+".md"): pageContent,
			path.Join("wiki", "index.md"):          appendIndexEntry(indexContent, slug, src.Title),
			path.Join("wiki", "overview.md"):       wiki.BuildOverviewContent(pages),
			path.Join("wiki", "log.md"): appendLogEntry(logContent, fmt.Sprintf(
				"## [%s] ingest | %s\n\nSource: %s\nPage: [[%s]]",
				now, src.Title, src.ID, slug,
			)),
		},
		result: &jobs.JobResult{
			Pages: []jobs.JobResultPage{
				{Slug: slug, Title: pageView.Title, Op: "upsert"},
			},
			SpecialDocs: []string{"index", "overview", "log"},
		},
	}, nil
}

func (s *Service) planLLMIngest(ctx context.Context, client llm.Client, src *sources.SourceMeta) (*ingestPlan, error) {
	content, err := s.sources.GetContent(src.ID)
	if err != nil {
		return nil, err
	}

	indexContent := s.wiki.ReadSpecialDocContent("index")
	overviewContent := s.wiki.ReadSpecialDocContent("overview")
	relatedPages := s.findRelatedPages(src.Title, content, 5)

	prompt := buildIngestPrompt(src, content, indexContent, overviewContent, relatedPages)

	resp, err := client.Complete(ctx, []llm.Message{
		{Role: "system", Content: "You are a knowledge management assistant. You analyze source material and produce structured WikiPatch JSON to build a wiki. You MUST return ONLY valid JSON matching the WikiPatch schema. No markdown fences, no explanation."},
		{Role: "user", Content: prompt},
	})
	if err != nil {
		return nil, fmt.Errorf("LLM request failed: %w", err)
	}

	patch, err := parsePatchResponse(resp)
	if err != nil {
		return &ingestPlan{
			fallback: true,
			warnings: []string{"Failed to parse LLM response, falling back"},
		}, nil
	}

	if err := validatePatch(patch, src.ID); err != nil {
		return &ingestPlan{
			fallback: true,
			warnings: []string{fmt.Sprintf("Patch validation failed: %v, falling back", err)},
		}, nil
	}
	return &ingestPlan{patch: patch}, nil
}

func (s *Service) buildPatchOutcomeLocked(patch *WikiPatch, src *sources.SourceMeta) (*ingestOutcome, error) {
	var resultPages []jobs.JobResultPage
	now := time.Now().Format("2006-01-02")
	files := make(map[string]string, len(patch.Pages)+3)
	for _, p := range patch.Pages {
		meta := wiki.PageMeta{
			Type:    p.Type,
			Title:   p.Title,
			Created: now,
			Updated: now,
			Sources: p.Sources,
			Tags:    []string{},
			Related: p.Related,
		}
		if meta.Type == "" {
			meta.Type = "source"
		}
		pageView, pageContent, err := s.wiki.PreparePageUpsert(p.Slug, meta, p.BodyMarkdown)
		if err != nil {
			return nil, fmt.Errorf("failed to upsert page %s: %w", p.Slug, err)
		}
		files[path.Join("wiki", "pages", p.Slug+".md")] = pageContent
		resultPages = append(resultPages, jobs.JobResultPage{
			Slug:  p.Slug,
			Title: pageView.Title,
			Op:    p.Op,
		})
	}
	if patch.IndexMarkdown != "" {
		files[path.Join("wiki", "index.md")] = patch.IndexMarkdown
	}
	if patch.OverviewMarkdown != "" {
		files[path.Join("wiki", "overview.md")] = patch.OverviewMarkdown
	}
	if patch.LogEntryMarkdown != "" {
		existingLog, err := s.readSpecialDocForMutation("log", "# Wiki Log\n")
		if err != nil {
			return nil, err
		}
		files[path.Join("wiki", "log.md")] = appendLogEntry(existingLog, patch.LogEntryMarkdown)
	}

	specialDocs := []string{}
	if patch.IndexMarkdown != "" {
		specialDocs = append(specialDocs, "index")
	}
	if patch.OverviewMarkdown != "" {
		specialDocs = append(specialDocs, "overview")
	}
	if patch.LogEntryMarkdown != "" {
		specialDocs = append(specialDocs, "log")
	}

	return &ingestOutcome{
		files: files,
		result: &jobs.JobResult{
			Pages:       resultPages,
			SpecialDocs: specialDocs,
		},
	}, nil
}

func (s *Service) findRelatedPages(title string, content string, maxPages int) []wiki.Page {
	pages, err := s.wiki.GetAllPages()
	if err != nil || len(pages) == 0 {
		return nil
	}

	keywords := extractKeywords(title + " " + content)
	type scored struct {
		page  wiki.Page
		score int
	}
	var scoredPages []scored
	for _, p := range pages {
		score := 0
		titleLower := strings.ToLower(p.Title)
		bodyLower := strings.ToLower(p.Content)
		for _, kw := range keywords {
			if strings.Contains(titleLower, kw) {
				score += 3
			}
			if strings.Contains(bodyLower, kw) {
				score += 1
			}
		}
		if score > 0 {
			scoredPages = append(scoredPages, scored{page: p, score: score})
		}
	}

	sort.Slice(scoredPages, func(i, j int) bool {
		return scoredPages[i].score > scoredPages[j].score
	})

	var result []wiki.Page
	for i, sp := range scoredPages {
		if i >= maxPages {
			break
		}
		result = append(result, sp.page)
	}
	return result
}

func extractKeywords(text string) []string {
	words := strings.Fields(strings.ToLower(text))
	stopWords := map[string]bool{
		"the": true, "a": true, "an": true, "is": true, "are": true,
		"was": true, "were": true, "be": true, "been": true, "and": true,
		"or": true, "but": true, "in": true, "on": true, "at": true,
		"to": true, "for": true, "of": true, "with": true, "by": true,
		"from": true, "it": true, "this": true, "that": true, "as": true,
	}
	seen := make(map[string]bool)
	var keywords []string
	for _, w := range words {
		w = strings.Trim(w, ".,;:!?\"'()[]{}#")
		if len(w) < 3 || stopWords[w] || seen[w] {
			continue
		}
		seen[w] = true
		keywords = append(keywords, w)
		if len(keywords) >= 20 {
			break
		}
	}
	return keywords
}

func buildIngestPrompt(src *sources.SourceMeta, content string, indexContent string, overviewContent string, relatedPages []wiki.Page) string {
	var b strings.Builder
	b.WriteString("Analyze the following source material and produce a WikiPatch JSON.\n\n")
	b.WriteString("## Source\n")
	b.WriteString(fmt.Sprintf("ID: %s\n", src.ID))
	b.WriteString(fmt.Sprintf("Title: %s\n\n", src.Title))
	b.WriteString("### Content\n")
	if len(content) > 8000 {
		b.WriteString(content[:8000])
		b.WriteString("\n... (truncated)\n")
	} else {
		b.WriteString(content)
	}
	b.WriteString("\n\n## Current Wiki Index\n")
	b.WriteString(indexContent)
	b.WriteString("\n\n## Current Wiki Overview\n")
	b.WriteString(overviewContent)

	if len(relatedPages) > 0 {
		b.WriteString("\n\n## Related Existing Pages\n")
		for _, p := range relatedPages {
			b.WriteString(fmt.Sprintf("\n### %s (slug: %s)\n", p.Title, p.Slug))
			pageContent := p.Content
			if len(pageContent) > 2000 {
				pageContent = pageContent[:2000] + "\n... (truncated)"
			}
			b.WriteString(pageContent)
		}
	}

	b.WriteString("\n\n## Instructions\n")
	b.WriteString("Return a WikiPatch JSON with this schema:\n")
	b.WriteString(`{
  "pages": [{"op":"upsert","slug":"...","title":"...","type":"source","bodyMarkdown":"...","sources":["` + src.ID + `"],"related":[]}],
  "indexMarkdown": "# Wiki Index\n...",
  "overviewMarkdown": "# Wiki Overview\n...",
  "logEntryMarkdown": "## [DATE] ingest | TITLE\n..."
}`)
	b.WriteString("\n\nRules:\n")
	b.WriteString("- op must be 'upsert'\n")
	b.WriteString("- bodyMarkdown must NOT contain frontmatter\n")
	b.WriteString("- You may update existing pages or create new ones\n")
	b.WriteString("- Include the source ID in sources array\n")
	b.WriteString("- Return ONLY valid JSON\n")

	return b.String()
}

func parsePatchResponse(resp string) (*WikiPatch, error) {
	resp = strings.TrimSpace(resp)
	// Strip markdown fences if present
	if strings.HasPrefix(resp, "```") {
		lines := strings.Split(resp, "\n")
		if len(lines) > 2 {
			resp = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}
	var patch WikiPatch
	if err := json.Unmarshal([]byte(resp), &patch); err != nil {
		return nil, fmt.Errorf("invalid patch JSON: %w", err)
	}
	return &patch, nil
}

func validatePatch(patch *WikiPatch, sourceID string) error {
	if len(patch.Pages) == 0 {
		return fmt.Errorf("patch must contain at least one page")
	}
	for _, p := range patch.Pages {
		if p.Op != "upsert" {
			return fmt.Errorf("only 'upsert' op is allowed, got %q", p.Op)
		}
		if err := storage.ValidateSlug(p.Slug); err != nil {
			return fmt.Errorf("invalid slug in patch: %w", err)
		}
		if p.Title == "" {
			return fmt.Errorf("page title is required")
		}
		if p.BodyMarkdown == "" {
			return fmt.Errorf("page body is required for slug %q", p.Slug)
		}
		if strings.HasPrefix(strings.TrimSpace(p.BodyMarkdown), "---") {
			return fmt.Errorf("bodyMarkdown must not contain frontmatter for slug %q", p.Slug)
		}
	}
	return nil
}

func titleToSlug(title string) string {
	s := strings.ToLower(title)
	s = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		if r == ' ' || r == '_' || r == '-' {
			return '-'
		}
		return -1
	}, s)
	// Collapse multiple hyphens
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if s == "" {
		s = "untitled"
	}
	return s
}

// Suppress unused import warning
var _ = log.Printf

func (s *Service) updateSourceState(src *sources.SourceMeta, status string, jobID string) error {
	src.IngestStatus = status
	src.LastJobID = &jobID
	return s.sources.UpdateMeta(src)
}

func (s *Service) persistFailedState(job *jobs.Job, src *sources.SourceMeta, runErr error) error {
	return s.store.WithWikiMutationLock(func() error {
		files, err := s.buildStateFiles(job, src, nil, nil, &jobs.JobError{
			Code:    "KM_JOB_FAILED",
			Message: runErr.Error(),
		})
		if err != nil {
			return err
		}
		return s.commitWikiFilesLocked(files)
	})
}

func (s *Service) commitIngestSuccessLocked(job *jobs.Job, src *sources.SourceMeta, outcome *ingestOutcome) error {
	files, err := s.buildStateFiles(job, src, outcome.result, outcome.warnings, nil)
	if err != nil {
		return err
	}
	for rel, content := range outcome.files {
		files[rel] = content
	}
	return s.commitWikiFilesLocked(files)
}

func (s *Service) buildStateFiles(job *jobs.Job, src *sources.SourceMeta, result *jobs.JobResult, warnings []string, jobErr *jobs.JobError) (map[string]string, error) {
	now := time.Now().Format(time.RFC3339)

	jobCopy := *job
	jobCopy.UpdatedAt = now
	jobCopy.Warnings = []string{}
	if warnings != nil {
		jobCopy.Warnings = warnings
	}

	srcCopy := *src
	srcCopy.LastJobID = &job.ID
	srcCopy.UpdatedAt = now

	if jobErr != nil {
		jobCopy.Status = "failed"
		jobCopy.FinishedAt = &now
		jobCopy.Result = nil
		jobCopy.Error = jobErr
		srcCopy.IngestStatus = "failed"
	} else {
		jobCopy.Status = "succeeded"
		jobCopy.FinishedAt = &now
		jobCopy.Result = result
		jobCopy.Error = nil
		srcCopy.IngestStatus = "ingested"
	}

	jobContent, err := marshalJSONIndented(jobCopy)
	if err != nil {
		return nil, err
	}
	sourceContent, err := marshalJSONIndented(srcCopy)
	if err != nil {
		return nil, err
	}

	return map[string]string{
		path.Join("jobs", job.ID+".json"):              jobContent,
		path.Join("raw", "sources", src.ID, "meta.json"): sourceContent,
	}, nil
}

func (s *Service) readSpecialDocForMutation(name string, defaultContent string) (string, error) {
	content, err := s.store.ReadText(path.Join("wiki", name+".md"))
	if err != nil {
		if os.IsNotExist(err) {
			return defaultContent, nil
		}
		return "", err
	}
	return content, nil
}

func (s *Service) commitWikiFilesLocked(files map[string]string) error {
	stagingDir, err := s.store.CreateTempDir()
	if err != nil {
		return err
	}
	targets := make(map[string]string, len(files))
	for rel, content := range files {
		stageRel := filepathToSlash(rel)
		stagePath := filepath.Join(stagingDir, filepath.FromSlash(stageRel))
		if err := os.MkdirAll(filepath.Dir(stagePath), 0755); err != nil {
			os.RemoveAll(stagingDir)
			return err
		}
		if err := os.WriteFile(stagePath, []byte(content), 0644); err != nil {
			os.RemoveAll(stagingDir)
			return err
		}
		targets[stageRel] = rel
	}
	return s.store.CommitStagedFiles(stagingDir, targets)
}

func appendIndexEntry(indexContent string, slug string, title string) string {
	entry := fmt.Sprintf("- [[%s|%s]]", slug, title)
	if !strings.Contains(indexContent, "[["+slug) {
		if strings.TrimSpace(indexContent) == "" {
			return "# Wiki Index\n\n" + entry
		}
		return strings.TrimRight(indexContent, "\n") + "\n" + entry + "\n"
	}
	return indexContent
}

func appendLogEntry(existing string, entry string) string {
	if strings.TrimSpace(existing) == "" {
		existing = "# Wiki Log\n"
	}
	return strings.TrimRight(existing, "\n") + "\n\n" + strings.TrimSpace(entry) + "\n"
}

func upsertPage(pages []wiki.Page, page wiki.Page) []wiki.Page {
	for i := range pages {
		if pages[i].Slug == page.Slug {
			pages[i] = page
			return pages
		}
	}
	return append(pages, page)
}

func filepathToSlash(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}

func marshalJSONIndented(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}
