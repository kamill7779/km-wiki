package jobs

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/sources"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/storage"
)

var ErrActiveIngestJob = errors.New("conflict: source already has active ingest job")

type JobError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

type JobResultPage struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Op    string `json:"op"`
}

type JobResult struct {
	Pages       []JobResultPage `json:"pages"`
	SpecialDocs []string        `json:"specialDocs"`
}

type Job struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	Status     string     `json:"status"`
	SourceID   string     `json:"sourceId"`
	CreatedAt  string     `json:"createdAt"`
	UpdatedAt  string     `json:"updatedAt"`
	StartedAt  *string    `json:"startedAt"`
	FinishedAt *string    `json:"finishedAt"`
	Warnings   []string   `json:"warnings"`
	Result     *JobResult `json:"result"`
	Error      *JobError  `json:"error"`
}

type Service struct {
	store   *storage.Store
	sources *sources.Service
	mu      sync.Mutex
}

func NewService(store *storage.Store, srcSvc *sources.Service) *Service {
	return &Service{
		store:   store,
		sources: srcSvc,
	}
}

func generateJobID() string {
	now := time.Now()
	b := make([]byte, 2)
	rand.Read(b)
	return fmt.Sprintf("job_%s_%02x%02x", now.Format("20060102_150405"), b[0], b[1])
}

func (s *Service) Create(jobType string, sourceID string) (*Job, error) {
	id := generateJobID()
	now := time.Now().Format(time.RFC3339)
	job := &Job{
		ID:        id,
		Type:      jobType,
		Status:    "queued",
		SourceID:  sourceID,
		CreatedAt: now,
		UpdatedAt: now,
		Warnings:  []string{},
	}
	if err := s.save(job); err != nil {
		return nil, err
	}
	return job, nil
}

func (s *Service) Get(id string) (*Job, error) {
	var job *Job
	err := s.store.WithWikiReadLock(func() error {
		var err error
		job, err = s.getUnlocked(id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return job, nil
}

func (s *Service) getUnlocked(id string) (*Job, error) {
	var job Job
	err := s.store.ReadJSON(path.Join("jobs", id+".json"), &job)
	if err != nil {
		return nil, fmt.Errorf("job not found: %s", id)
	}
	return &job, nil
}

func (s *Service) SetRunning(id string) error {
	job, err := s.Get(id)
	if err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	job.Status = "running"
	job.StartedAt = &now
	job.UpdatedAt = now
	return s.save(job)
}

func (s *Service) SetSucceeded(id string, result *JobResult, warnings []string) error {
	job, err := s.Get(id)
	if err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	job.Status = "succeeded"
	job.FinishedAt = &now
	job.UpdatedAt = now
	job.Result = result
	if warnings != nil {
		job.Warnings = warnings
	}
	return s.save(job)
}

func (s *Service) SetFailed(id string, jobErr *JobError) error {
	job, err := s.Get(id)
	if err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	job.Status = "failed"
	job.FinishedAt = &now
	job.UpdatedAt = now
	job.Result = nil
	job.Error = jobErr
	return s.save(job)
}

func (s *Service) List(limit int, cursor string, statusFilter string) ([]Job, *string, error) {
	var all []Job
	err := s.store.WithWikiReadLock(func() error {
		entries, err := s.store.ListDir("jobs")
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			var j Job
			if err := s.store.ReadJSON(path.Join("jobs", e.Name()), &j); err != nil {
				continue
			}
			if statusFilter != "" && j.Status != statusFilter {
				continue
			}
			all = append(all, j)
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
		for i, j := range all {
			if j.ID == cursor {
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

func (s *Service) HasActiveJobForSource(sourceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasActiveJobForSourceLocked(sourceID)
}

func (s *Service) HasActiveJobForSourceLocked(sourceID string) bool {
	return s.hasActiveJobForSourceLocked(sourceID)
}

func (s *Service) WithLock(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn()
}

func (s *Service) hasActiveJobForSourceLocked(sourceID string) bool {
	entries, err := s.store.ListDir("jobs")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var j Job
		if err := s.store.ReadJSON(path.Join("jobs", e.Name()), &j); err != nil {
			continue
		}
		if j.SourceID == sourceID && (j.Status == "queued" || j.Status == "running") {
			return true
		}
	}
	return false
}

func (s *Service) CreateIngestJob(sourceID string) (*Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createIngestJobLocked(sourceID)
}

func (s *Service) CreateIngestJobLocked(sourceID string) (*Job, error) {
	return s.createIngestJobLocked(sourceID)
}

func (s *Service) createIngestJobLocked(sourceID string) (*Job, error) {
	if s.hasActiveJobForSourceLocked(sourceID) {
		return nil, ErrActiveIngestJob
	}

	id := generateJobID()
	now := time.Now().Format(time.RFC3339)
	job := &Job{
		ID:        id,
		Type:      "ingest",
		Status:    "running",
		SourceID:  sourceID,
		CreatedAt: now,
		UpdatedAt: now,
		StartedAt: &now,
		Warnings:  []string{},
	}
	if err := s.save(job); err != nil {
		return nil, err
	}
	return job, nil
}

func (s *Service) RecoverInterruptedJobs() int {
	entries, err := s.store.ListDir("jobs")
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var j Job
		if err := s.store.ReadJSON(path.Join("jobs", e.Name()), &j); err != nil {
			continue
		}
		if j.Status == "queued" || j.Status == "running" {
			now := time.Now().Format(time.RFC3339)
			j.Status = "failed"
			j.FinishedAt = &now
			j.UpdatedAt = now
			j.Error = &JobError{
				Code:    "KM_JOB_INTERRUPTED",
				Message: "Job interrupted by process restart",
				Details: map[string]any{"phase": "startup-recovery"},
			}
			if err := s.save(&j); err != nil {
				log.Printf("Failed to recover job %s: %v", j.ID, err)
			} else {
				if s.sources != nil && j.SourceID != "" {
					src, err := s.sources.Get(j.SourceID)
					if err != nil {
						log.Printf("Failed to load source %s for recovered job %s: %v", j.SourceID, j.ID, err)
					} else {
						shouldReconcile := src.IngestStatus == "running"
						if src.LastJobID == nil || *src.LastJobID == j.ID {
							shouldReconcile = true
						}
						if shouldReconcile {
							src.IngestStatus = "failed"
							src.LastJobID = &j.ID
							if err := s.sources.UpdateMeta(src); err != nil {
								log.Printf("Failed to reconcile source %s for recovered job %s: %v", j.SourceID, j.ID, err)
							}
						}
					}
				}
				count++
			}
		}
	}
	return count
}

func (s *Service) save(job *Job) error {
	return s.store.WriteJSONAtomic(path.Join("jobs", job.ID+".json"), job)
}
