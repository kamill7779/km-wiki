package wiki

import (
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/storage"
)

var wikilinkRe = regexp.MustCompile(`\[\[([^\]|]+)(?:\|[^\]]+)?\]\]`)

var validSpecialDocs = map[string]bool{
	"index":    true,
	"overview": true,
	"log":      true,
}

func IsValidSpecialDoc(name string) bool {
	return validSpecialDocs[name]
}

// ---- Page types ----

type PageMeta struct {
	Type      string   `json:"type"`
	Title     string   `json:"title"`
	Created   string   `json:"created"`
	Updated   string   `json:"updated"`
	Sources   []string `json:"sources"`
	Tags      []string `json:"tags"`
	Related   []string `json:"related"`
	Revision  int      `json:"revision"`
}

type Page struct {
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Type      string   `json:"type"`
	Summary   string   `json:"summary,omitempty"`
	UpdatedAt string   `json:"updatedAt"`
	Revision  int      `json:"revision"`
	Sources   []string `json:"sources"`
	Links     []string `json:"links"`
	Content   string   `json:"content,omitempty"`
}

type CreatePageRequest struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Type    string   `json:"type,omitempty"`
	Content string   `json:"content"`
	Sources []string `json:"sources,omitempty"`
}

type UpdatePageRequest struct {
	Content  string `json:"content"`
	Revision int    `json:"revision"`
}

// ---- Special Doc types ----

type SpecialDoc struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	UpdatedAt string `json:"updatedAt"`
	Revision  int    `json:"revision"`
	ReadOnly  bool   `json:"readonly"`
	Content   string `json:"content"`
}

type UpdateSpecialDocRequest struct {
	Content  string `json:"content"`
	Revision int    `json:"revision"`
}

// ---- Service ----

type Service struct {
	store *storage.Store
}

func NewService(store *storage.Store) *Service {
	s := &Service{store: store}
	s.ensureSpecialDocs()
	return s
}

func (s *Service) ensureSpecialDocs() {
	for _, name := range []string{"index", "overview", "log"} {
		rel := path.Join("wiki", name+".md")
		if !s.store.Exists(rel) {
			title := strings.Title(name)
			content := fmt.Sprintf("# Wiki %s\n", title)
			if err := s.store.WriteTextAtomic(rel, content); err != nil {
				log.Printf("failed to initialize special doc %s: %v", name, err)
			}
		}
	}
}

// ---- Page CRUD ----

func (s *Service) CreatePage(req CreatePageRequest) (*Page, error) {
	if err := storage.ValidateSlug(req.Slug); err != nil {
		return nil, fmt.Errorf("slug validation failed: %w", err)
	}
	if req.Title == "" {
		return nil, fmt.Errorf("validation failed: title is required")
	}

	rel := path.Join("wiki", "pages", req.Slug+".md")

	pageType := req.Type
	if pageType == "" {
		pageType = "manual"
	}

	now := time.Now()
	meta := PageMeta{
		Type:     pageType,
		Title:    req.Title,
		Created:  now.Format("2006-01-02"),
		Updated:  now.Format("2006-01-02"),
		Sources:  req.Sources,
		Tags:     []string{},
		Related:  []string{},
		Revision: 1,
	}
	if meta.Sources == nil {
		meta.Sources = []string{}
	}

	body := req.Content
	if body == "" {
		body = fmt.Sprintf("# %s\n", req.Title)
	}

	full := buildFrontmatter(meta) + "\n" + body
	err := s.store.WithWikiMutationLock(func() error {
		if s.store.Exists(rel) {
			return fmt.Errorf("page already exists: %s", req.Slug)
		}
		return s.store.WriteTextAtomic(rel, full)
	})
	if err != nil {
		return nil, err
	}

	return s.GetPage(req.Slug)
}

func (s *Service) GetPage(slug string) (*Page, error) {
	var page *Page
	err := s.store.WithWikiReadLock(func() error {
		var err error
		page, err = s.getPageUnlocked(slug)
		return err
	})
	if err != nil {
		return nil, err
	}
	return page, nil
}

func (s *Service) getPageUnlocked(slug string) (*Page, error) {
	if err := storage.ValidateSlug(slug); err != nil {
		return nil, err
	}
	rel := path.Join("wiki", "pages", slug+".md")
	content, err := s.store.ReadText(rel)
	if err != nil {
		return nil, fmt.Errorf("not found: %s", slug)
	}
	meta, body := parseFrontmatter(content)
	links := extractWikilinks(body)
	summary := extractSummary(body)

	return &Page{
		Slug:      slug,
		Title:     meta.Title,
		Type:      meta.Type,
		Summary:   summary,
		UpdatedAt: meta.Updated,
		Revision:  meta.Revision,
		Sources:   meta.Sources,
		Links:     links,
		Content:   body,
	}, nil
}

func (s *Service) UpdatePage(slug string, req UpdatePageRequest) (*Page, error) {
	if err := storage.ValidateSlug(slug); err != nil {
		return nil, err
	}
	rel := path.Join("wiki", "pages", slug+".md")
	err := s.store.WithWikiMutationLock(func() error {
		content, err := s.store.ReadText(rel)
		if err != nil {
			return fmt.Errorf("not found: %s", slug)
		}
		meta, _ := parseFrontmatter(content)
		if meta.Revision != req.Revision {
			return fmt.Errorf("revision conflict: expected %d, got %d", meta.Revision, req.Revision)
		}
		meta.Revision++
		meta.Updated = time.Now().Format("2006-01-02")
		full := buildFrontmatter(meta) + "\n" + req.Content
		return s.store.WriteTextAtomic(rel, full)
	})
	if err != nil {
		return nil, err
	}
	return s.GetPage(slug)
}

func (s *Service) DeletePage(slug string) error {
	if err := storage.ValidateSlug(slug); err != nil {
		return err
	}
	rel := path.Join("wiki", "pages", slug+".md")
	return s.store.WithWikiMutationLock(func() error {
		if !s.store.Exists(rel) {
			return fmt.Errorf("not found: %s", slug)
		}
		return s.store.Remove(rel)
	})
}

func (s *Service) ListPages(limit int, cursor string, sortField string) ([]Page, *string, error) {
	var all []Page
	err := s.store.WithWikiReadLock(func() error {
		var err error
		all, err = s.getAllPagesUnlocked()
		return err
	})
	if err != nil {
		return nil, nil, err
	}

	sort.Slice(all, func(i, j int) bool {
		return all[i].Title < all[j].Title
	})

	start := 0
	if cursor != "" {
		for i, p := range all {
			if p.Slug == cursor {
				start = i + 1
				break
			}
		}
	}
	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	result := all[start:end]

	var next *string
	if end < len(all) {
		n := all[end-1].Slug
		next = &n
	}

	return result, next, nil
}

// ---- Special Docs ----

func (s *Service) GetSpecialDoc(name string) (*SpecialDoc, error) {
	var doc *SpecialDoc
	err := s.store.WithWikiReadLock(func() error {
		var err error
		doc, err = s.getSpecialDocUnlocked(name)
		return err
	})
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func (s *Service) getSpecialDocUnlocked(name string) (*SpecialDoc, error) {
	rel := path.Join("wiki", name+".md")
	content, err := s.store.ReadText(rel)
	if err != nil {
		if os.IsNotExist(err) {
			content = fmt.Sprintf("# Wiki %s\n", strings.Title(name))
		} else {
			return nil, err
		}
	}
	titles := map[string]string{
		"index":    "Wiki Index",
		"overview": "Wiki Overview",
		"log":      "Wiki Log",
	}
	rev := computeRevision(content)
	updatedAt := time.Now().Format(time.RFC3339)
	if resolved, err := s.store.ResolvePath(rel); err == nil {
		if info, err := os.Stat(resolved); err == nil {
			updatedAt = info.ModTime().Format(time.RFC3339)
		}
	}
	return &SpecialDoc{
		Name:      name,
		Title:     titles[name],
		UpdatedAt: updatedAt,
		Revision:  rev,
		ReadOnly:  name == "log",
		Content:   content,
	}, nil
}

func (s *Service) UpdateSpecialDoc(name string, req UpdateSpecialDocRequest) (*SpecialDoc, error) {
	if name == "log" {
		return nil, fmt.Errorf("conflict: log is read-only")
	}
	rel := path.Join("wiki", name+".md")
	err := s.store.WithWikiMutationLock(func() error {
		existing, err := s.store.ReadText(rel)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		currentRev := computeRevision(existing)
		if currentRev != req.Revision {
			return fmt.Errorf("revision conflict: expected %d, got %d", currentRev, req.Revision)
		}
		return s.store.WriteTextAtomic(rel, req.Content)
	})
	if err != nil {
		return nil, err
	}
	return s.GetSpecialDoc(name)
}

func (s *Service) AppendLog(entry string) error {
	rel := path.Join("wiki", "log.md")
	existing, err := s.store.ReadText(rel)
	if err != nil {
		if os.IsNotExist(err) {
			existing = "# Wiki Log\n"
		} else {
			return err
		}
	}
	updated := existing + "\n" + entry + "\n"
	return s.store.WriteTextAtomic(rel, updated)
}

func (s *Service) WriteSpecialDocDirect(name string, content string) error {
	rel := path.Join("wiki", name+".md")
	return s.store.WriteTextAtomic(rel, content)
}

func (s *Service) ReadSpecialDocContent(name string) string {
	var content string
	_ = s.store.WithWikiReadLock(func() error {
		content = s.readSpecialDocContentUnlocked(name)
		return nil
	})
	return content
}

func (s *Service) readSpecialDocContentUnlocked(name string) string {
	rel := path.Join("wiki", name+".md")
	content, err := s.store.ReadText(rel)
	if err != nil {
		return ""
	}
	return content
}

// ---- Source reference check ----

func (s *Service) IsSourceReferenced(sourceID string) bool {
	var referenced bool
	_ = s.store.WithWikiReadLock(func() error {
		referenced = s.isSourceReferencedUnlocked(sourceID)
		return nil
	})
	return referenced
}

func (s *Service) IsSourceReferencedLocked(sourceID string) bool {
	return s.isSourceReferencedUnlocked(sourceID)
}

func (s *Service) isSourceReferencedUnlocked(sourceID string) bool {
	entries, _ := s.store.ListDir(path.Join("wiki", "pages"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		slug := strings.TrimSuffix(e.Name(), ".md")
		page, err := s.getPageUnlocked(slug)
		if err != nil {
			continue
		}
		for _, src := range page.Sources {
			if src == sourceID {
				return true
			}
		}
	}
	return false
}

// ---- Upsert for ingest ----

func (s *Service) UpsertPage(slug string, meta PageMeta, body string) error {
	_, full, err := s.PreparePageUpsert(slug, meta, body)
	if err != nil {
		return err
	}
	return s.store.WriteTextAtomic(path.Join("wiki", "pages", slug+".md"), full)
}

func (s *Service) PreparePageUpsert(slug string, meta PageMeta, body string) (Page, string, error) {
	if err := storage.ValidateSlug(slug); err != nil {
		return Page{}, "", err
	}
	rel := path.Join("wiki", "pages", slug+".md")
	if meta.Sources == nil {
		meta.Sources = []string{}
	}
	if meta.Tags == nil {
		meta.Tags = []string{}
	}
	if meta.Related == nil {
		meta.Related = []string{}
	}
	existing, err := s.store.ReadText(rel)
	if err == nil {
		oldMeta, _ := parseFrontmatter(existing)
		meta.Revision = oldMeta.Revision + 1
		meta.Created = oldMeta.Created
		// Merge sources
		srcSet := make(map[string]bool)
		for _, src := range oldMeta.Sources {
			srcSet[src] = true
		}
		for _, src := range meta.Sources {
			srcSet[src] = true
		}
		merged := make([]string, 0, len(srcSet))
		for src := range srcSet {
			merged = append(merged, src)
		}
		sort.Strings(merged)
		meta.Sources = merged
	} else if os.IsNotExist(err) {
		meta.Revision = 1
	} else {
		return Page{}, "", err
	}

	full := buildFrontmatter(meta) + "\n" + body
	return buildPage(slug, meta, body), full, nil
}

// ---- Helpers ----

func buildFrontmatter(meta PageMeta) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(fmt.Sprintf("type: %s\n", meta.Type))
	b.WriteString(fmt.Sprintf("title: %s\n", meta.Title))
	b.WriteString(fmt.Sprintf("created: %s\n", meta.Created))
	b.WriteString(fmt.Sprintf("updated: %s\n", meta.Updated))
	b.WriteString(fmt.Sprintf("revision: %d\n", meta.Revision))
	b.WriteString("sources:\n")
	for _, s := range meta.Sources {
		b.WriteString(fmt.Sprintf("  - %s\n", s))
	}
	b.WriteString("tags:\n")
	for _, t := range meta.Tags {
		b.WriteString(fmt.Sprintf("  - %s\n", t))
	}
	b.WriteString("related:\n")
	for _, r := range meta.Related {
		b.WriteString(fmt.Sprintf("  - %s\n", r))
	}
	b.WriteString("---")
	return b.String()
}

func parseFrontmatter(content string) (PageMeta, string) {
	meta := PageMeta{
		Sources: []string{},
		Tags:    []string{},
		Related: []string{},
	}
	if !strings.HasPrefix(content, "---\n") {
		return meta, content
	}
	end := strings.Index(content[4:], "\n---")
	if end < 0 {
		return meta, content
	}
	frontmatter := content[4 : 4+end]
	body := strings.TrimPrefix(content[4+end+4:], "\n")

	var currentList *[]string
	for _, line := range strings.Split(frontmatter, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "- ") {
			val := strings.TrimPrefix(line, "- ")
			if currentList != nil {
				*currentList = append(*currentList, val)
			}
			continue
		}
		currentList = nil
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		switch key {
		case "type":
			meta.Type = val
		case "title":
			meta.Title = val
		case "created":
			meta.Created = val
		case "updated":
			meta.Updated = val
		case "revision":
			fmt.Sscanf(val, "%d", &meta.Revision)
		case "sources":
			currentList = &meta.Sources
		case "tags":
			currentList = &meta.Tags
		case "related":
			currentList = &meta.Related
		}
	}
	return meta, body
}

func extractWikilinks(body string) []string {
	matches := wikilinkRe.FindAllStringSubmatch(body, -1)
	seen := make(map[string]bool)
	var links []string
	for _, m := range matches {
		slug := strings.TrimSpace(m[1])
		if !seen[slug] {
			seen[slug] = true
			links = append(links, slug)
		}
	}
	if links == nil {
		links = []string{}
	}
	return links
}

func extractSummary(body string) string {
	lines := strings.Split(body, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if len(trimmed) > 100 {
			return trimmed[:100] + "..."
		}
		return trimmed
	}
	return ""
}

func computeRevision(content string) int {
	if content == "" {
		return 0
	}
	h := sha256.Sum256([]byte(content))
	// Use first 4 bytes as int
	return int(h[0])<<24 | int(h[1])<<16 | int(h[2])<<8 | int(h[3])
}

func (s *Service) GetAllPages() ([]Page, error) {
	var all []Page
	err := s.store.WithWikiReadLock(func() error {
		var err error
		all, err = s.getAllPagesUnlocked()
		return err
	})
	if err != nil {
		return nil, err
	}
	return all, nil
}

func (s *Service) GetAllPagesLocked() ([]Page, error) {
	return s.getAllPagesUnlocked()
}

func (s *Service) getAllPagesUnlocked() ([]Page, error) {
	entries, err := s.store.ListDir(path.Join("wiki", "pages"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var all []Page
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		slug := strings.TrimSuffix(e.Name(), ".md")
		page, err := s.getPageUnlocked(slug)
		if err != nil {
			continue
		}
		all = append(all, *page)
	}
	return all, nil
}

func buildPage(slug string, meta PageMeta, body string) Page {
	return Page{
		Slug:      slug,
		Title:     meta.Title,
		Type:      meta.Type,
		Summary:   extractSummary(body),
		UpdatedAt: meta.Updated,
		Revision:  meta.Revision,
		Sources:   append([]string{}, meta.Sources...),
		Links:     extractWikilinks(body),
		Content:   body,
	}
}

func BuildOverviewContent(pages []Page) string {
	sorted := append([]Page{}, pages...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Title == sorted[j].Title {
			return sorted[i].Slug < sorted[j].Slug
		}
		return sorted[i].Title < sorted[j].Title
	})

	var b strings.Builder
	b.WriteString("# Wiki Overview\n\n")
	b.WriteString(fmt.Sprintf("This wiki currently contains %d pages.\n\n", len(sorted)))
	b.WriteString("## Pages\n\n")
	for _, p := range sorted {
		b.WriteString(fmt.Sprintf("- **%s** (%s): %s\n", p.Title, p.Type, p.Summary))
	}
	return b.String()
}
