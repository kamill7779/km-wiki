package sources

import (
	"crypto/rand"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/storage"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/wiki"
)

const (
	DefaultMaxUploadBytes = 10 * 1024 * 1024 // 10 MB
)

var allowedExtensions = map[string]bool{
	".md":       true,
	".markdown": true,
	".txt":      true,
}

type SourceMeta struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	Filename     string  `json:"filename"`
	ContentType  string  `json:"contentType"`
	Size         int     `json:"size"`
	CreatedAt    string  `json:"createdAt"`
	UpdatedAt    string  `json:"updatedAt"`
	IngestStatus string  `json:"ingestStatus"`
	LastJobID    *string `json:"lastJobId"`
}

type Service struct {
	store          *storage.Store
	maxUploadBytes int64
}

func NewService(store *storage.Store, maxUploadBytes int64) *Service {
	if maxUploadBytes <= 0 {
		maxUploadBytes = DefaultMaxUploadBytes
	}
	return &Service{store: store, maxUploadBytes: maxUploadBytes}
}

func (s *Service) MaxUploadBytes() int64 {
	return s.maxUploadBytes
}

func generateSourceID() string {
	now := time.Now()
	b := make([]byte, 2)
	rand.Read(b)
	return fmt.Sprintf("src_%s_%02x%02x", now.Format("20060102_150405"), b[0], b[1])
}

func (s *Service) Create(filename string, data []byte) (*SourceMeta, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	if !allowedExtensions[ext] {
		return nil, fmt.Errorf("unsupported file extension %q", ext)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("empty file")
	}

	id := generateSourceID()
	now := time.Now().Format(time.RFC3339)
	title := strings.TrimSuffix(filepath.Base(filename), ext)

	contentType := "text/markdown"
	if ext == ".txt" {
		contentType = "text/plain"
	}

	meta := &SourceMeta{
		ID:           id,
		Title:        title,
		Filename:     filename,
		ContentType:  contentType,
		Size:         len(data),
		CreatedAt:    now,
		UpdatedAt:    now,
		IngestStatus: "pending",
		LastJobID:    nil,
	}

	srcDir := path.Join("raw", "sources", id)
	if err := s.store.WriteTextAtomic(path.Join(srcDir, "original.md"), string(data)); err != nil {
		return nil, err
	}
	if err := s.store.WriteJSONAtomic(path.Join(srcDir, "meta.json"), meta); err != nil {
		return nil, err
	}
	return meta, nil
}

func (s *Service) Get(id string) (*SourceMeta, error) {
	var meta *SourceMeta
	err := s.store.WithWikiReadLock(func() error {
		var err error
		meta, err = s.getUnlocked(id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return meta, nil
}

func (s *Service) getUnlocked(id string) (*SourceMeta, error) {
	var meta SourceMeta
	err := s.store.ReadJSON(path.Join("raw", "sources", id, "meta.json"), &meta)
	if err != nil {
		return nil, fmt.Errorf("source not found: %s", id)
	}
	return &meta, nil
}

func (s *Service) GetContent(id string) (string, error) {
	var content string
	err := s.store.WithWikiReadLock(func() error {
		var err error
		content, err = s.store.ReadText(path.Join("raw", "sources", id, "original.md"))
		return err
	})
	return content, err
}

func (s *Service) List(limit int, cursor string, sortField string) ([]SourceMeta, *string, error) {
	var all []SourceMeta
	err := s.store.WithWikiReadLock(func() error {
		entries, err := s.store.ListDir(path.Join("raw", "sources"))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			var m SourceMeta
			err := s.store.ReadJSON(path.Join("raw", "sources", e.Name(), "meta.json"), &m)
			if err != nil {
				continue
			}
			all = append(all, m)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	sort.Slice(all, func(i, j int) bool {
		return all[i].CreatedAt > all[j].CreatedAt
	})

	start := 0
	if cursor != "" {
		for i, m := range all {
			if m.ID == cursor {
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
		n := all[end-1].ID
		next = &n
	}

	return result, next, nil
}

func (s *Service) Delete(id string, wikiSvc *wiki.Service) error {
	return s.DeleteWithCheck(id, wikiSvc, nil)
}

func (s *Service) DeleteWithCheck(id string, wikiSvc *wiki.Service, activeJob func(string) bool) error {
	return s.store.WithWikiMutationLock(func() error {
		meta, err := s.getUnlocked(id)
		if err != nil {
			return fmt.Errorf("not found: %s", id)
		}
		if activeJob != nil && activeJob(id) {
			return fmt.Errorf("conflict: source already has active ingest job")
		}
		if meta.IngestStatus != "pending" {
			return fmt.Errorf("conflict: source already ingested")
		}
		if wikiSvc != nil && wikiSvc.IsSourceReferencedLocked(id) {
			return fmt.Errorf("conflict: source referenced by pages")
		}
		return s.store.Remove(path.Join("raw", "sources", id))
	})
}

func (s *Service) UpdateMeta(meta *SourceMeta) error {
	meta.UpdatedAt = time.Now().Format(time.RFC3339)
	return s.store.WriteJSONAtomic(path.Join("raw", "sources", meta.ID, "meta.json"), meta)
}

func (s *Service) ListAll() ([]SourceMeta, error) {
	var all []SourceMeta
	err := s.store.WithWikiReadLock(func() error {
		entries, err := s.store.ListDir(path.Join("raw", "sources"))
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			var m SourceMeta
			if err := s.store.ReadJSON(path.Join("raw", "sources", e.Name(), "meta.json"), &m); err != nil {
				continue
			}
			all = append(all, m)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return all, nil
}
