package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/chat"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/config"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/graph"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/ingest"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/jobs"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/llm"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/search"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/sources"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/storage"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/wiki"
)

const Version = "0.1.0"

type Capabilities struct {
	SourceUpload bool `json:"sourceUpload"`
	Ingest       bool `json:"ingest"`
	Chat         bool `json:"chat"`
	Graph        bool `json:"graph"`
}

type AppInfo struct {
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	DataDirReady bool         `json:"dataDirReady"`
	Capabilities Capabilities `json:"capabilities"`
}

type Server struct {
	Store     *storage.Store
	Config    *config.Service
	Sources   *sources.Service
	Wiki      *wiki.Service
	Jobs      *jobs.Service
	Ingest    *ingest.Service
	Search    *search.Service
	Graph     *graph.Service
	Chat      *chat.Service
	LLM       llm.Client
	PublicDir string
	Mux       *http.ServeMux
	ready     bool
}

func NewServer(store *storage.Store, publicDir string) *Server {
	s := &Server{
		Store:     store,
		PublicDir: publicDir,
		Mux:       http.NewServeMux(),
		ready:     true,
	}
	s.routes()
	return s
}

func (s *Server) SetReady(ready bool) {
	s.ready = ready
}

func (s *Server) routes() {
	s.Mux.HandleFunc("GET /health", s.handleHealth)
	s.Mux.HandleFunc("GET /api/v1/app", s.handleApp)

	// LLM Config
	s.Mux.HandleFunc("GET /api/v1/config/llm", s.handleGetLLMConfig)
	s.Mux.HandleFunc("PUT /api/v1/config/llm", s.handlePutLLMConfig)
	s.Mux.HandleFunc("POST /api/v1/config/llm/test", s.handleTestLLMConfig)

	// Sources
	s.Mux.HandleFunc("GET /api/v1/sources", s.handleListSources)
	s.Mux.HandleFunc("POST /api/v1/sources", s.handleCreateSource)
	s.Mux.HandleFunc("GET /api/v1/sources/{id}", s.handleGetSource)
	s.Mux.HandleFunc("DELETE /api/v1/sources/{id}", s.handleDeleteSource)
	s.Mux.HandleFunc("POST /api/v1/sources/{id}/ingest", s.handleIngest)

	// Jobs
	s.Mux.HandleFunc("GET /api/v1/jobs", s.handleListJobs)
	s.Mux.HandleFunc("GET /api/v1/jobs/{id}", s.handleGetJob)

	// Pages
	s.Mux.HandleFunc("GET /api/v1/pages", s.handleListPages)
	s.Mux.HandleFunc("POST /api/v1/pages", s.handleCreatePage)
	s.Mux.HandleFunc("GET /api/v1/pages/{slug}", s.handleGetPage)
	s.Mux.HandleFunc("PUT /api/v1/pages/{slug}", s.handleUpdatePage)
	s.Mux.HandleFunc("DELETE /api/v1/pages/{slug}", s.handleDeletePage)

	// Special wiki docs
	s.Mux.HandleFunc("GET /api/v1/wiki/special/{name}", s.handleGetSpecialDoc)
	s.Mux.HandleFunc("PUT /api/v1/wiki/special/{name}", s.handlePutSpecialDoc)

	// Search
	s.Mux.HandleFunc("GET /api/v1/search", s.handleSearch)

	// Graph
	s.Mux.HandleFunc("GET /api/v1/graph", s.handleGraph)

	// Chat
	s.Mux.HandleFunc("POST /api/v1/chat", s.handleChat)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	wrapped := &statusWriter{ResponseWriter: w, status: 200}

	// API and health routes go through mux
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/health" {
		s.Mux.ServeHTTP(wrapped, r)
	} else if s.PublicDir != "" {
		// SPA static file serving
		s.serveStatic(wrapped, r)
	} else {
		// No public dir: return a simple message
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(200)
			fmt.Fprint(w, "km-wiki server is running. API available at /api/v1")
		} else {
			s.Mux.ServeHTTP(wrapped, r)
		}
	}
	log.Printf("%s %s %d %s", r.Method, r.URL.Path, wrapped.status, time.Since(start))
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	// Try to serve the file directly
	filePath := filepath.Join(s.PublicDir, filepath.Clean(r.URL.Path))
	if info, err := os.Stat(filePath); err == nil && !info.IsDir() {
		http.ServeFile(w, r, filePath)
		return
	}
	// SPA fallback: serve index.html
	indexPath := filepath.Join(s.PublicDir, "index.html")
	if _, err := os.Stat(indexPath); err == nil {
		http.ServeFile(w, r, indexPath)
		return
	}
	http.NotFound(w, r)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

// ---- Health & App ----

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !s.ready {
		WriteError(w, http.StatusServiceUnavailable, ErrInternalError, "Service not ready", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, AppInfo{
		Name:         "km-wiki",
		Version:      Version,
		DataDirReady: s.ready,
		Capabilities: Capabilities{
			SourceUpload: true,
			Ingest:       true,
			Chat:         true,
			Graph:        true,
		},
	})
}

// ---- LLM Config ----

func (s *Server) handleGetLLMConfig(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Config service not initialized", nil)
		return
	}
	resp, err := s.Config.GetMasked()
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutLLMConfig(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Config service not initialized", nil)
		return
	}
	var req config.LLMConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "Invalid JSON", nil)
		return
	}
	if err := s.Config.Save(req); err != nil {
		if err.Error() == "validation failed" {
			WriteError(w, http.StatusBadRequest, ErrValidationFailed, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	// Rebuild LLM client
	s.rebuildLLMClient()
	resp, _ := s.Config.GetMasked()
	WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTestLLMConfig(w http.ResponseWriter, r *http.Request) {
	if s.Config == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Config service not initialized", nil)
		return
	}
	cfg, err := s.Config.GetFull()
	if err != nil || cfg.APIKey == "" {
		WriteError(w, http.StatusBadRequest, ErrLLMNotConfigured, "LLM not configured", nil)
		return
	}
	client := llm.NewOpenAIClient(cfg.BaseURL, cfg.Model, cfg.APIKey)
	err = client.Test(r.Context())
	if err != nil {
		WriteError(w, http.StatusBadGateway, ErrLLMRequestFailed, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) rebuildLLMClient() {
	cfg, err := s.Config.GetFull()
	if err != nil || cfg.APIKey == "" {
		s.LLM = nil
		return
	}
	s.LLM = llm.NewOpenAIClient(cfg.BaseURL, cfg.Model, cfg.APIKey)
}

func (s *Server) RebuildLLMClientPublic() {
	if s.Config == nil {
		return
	}
	s.rebuildLLMClient()
}

// ---- Sources ----

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	if s.Sources == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Sources service not initialized", nil)
		return
	}
	limit, cursor, sortField := parsePagination(r)
	list, next, err := s.Sources.List(limit, cursor, sortField)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteList(w, list, len(list), next)
}

func (s *Server) handleCreateSource(w http.ResponseWriter, r *http.Request) {
	if s.Sources == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Sources service not initialized", nil)
		return
	}
	maxBytes := s.Sources.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	if err := r.ParseMultipartForm(maxBytes); err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "File too large or invalid form", nil)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "Missing file field", nil)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "Cannot read file", nil)
		return
	}
	src, err := s.Sources.Create(header.Filename, data)
	if err != nil {
		if strings.Contains(err.Error(), "unsupported") || strings.Contains(err.Error(), "empty") {
			WriteError(w, http.StatusBadRequest, ErrValidationFailed, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusCreated, src)
}

func (s *Server) handleGetSource(w http.ResponseWriter, r *http.Request) {
	if s.Sources == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Sources service not initialized", nil)
		return
	}
	id := r.PathValue("id")
	src, err := s.Sources.Get(id)
	if err != nil {
		WriteError(w, http.StatusNotFound, ErrNotFound, "Source not found", nil)
		return
	}
	WriteJSON(w, http.StatusOK, src)
}

func (s *Server) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	if s.Sources == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Sources service not initialized", nil)
		return
	}
	id := r.PathValue("id")
	var err error
	if s.Jobs != nil {
		err = s.Jobs.WithLock(func() error {
			return s.Sources.DeleteWithCheck(id, s.Wiki, s.Jobs.HasActiveJobForSourceLocked)
		})
	} else {
		err = s.Sources.Delete(id, s.Wiki)
	}
	if err != nil {
		if strings.Contains(err.Error(), "conflict") || strings.Contains(err.Error(), "referenced") || strings.Contains(err.Error(), "ingested") {
			WriteError(w, http.StatusConflict, ErrConflict, err.Error(), nil)
			return
		}
		if strings.Contains(err.Error(), "not found") {
			WriteError(w, http.StatusNotFound, ErrNotFound, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Ingest ----

func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	if s.Ingest == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Ingest service not initialized", nil)
		return
	}
	id := r.PathValue("id")
	jobID, err := s.Ingest.Run(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			WriteError(w, http.StatusNotFound, ErrNotFound, err.Error(), nil)
			return
		}
		if strings.Contains(err.Error(), "conflict") || strings.Contains(err.Error(), "already") {
			WriteError(w, http.StatusConflict, ErrConflict, err.Error(), nil)
			return
		}
		if strings.Contains(err.Error(), "not configured") {
			// Fallback ingest still works without LLM, this shouldn't be an error
			// but if truly not possible:
			WriteError(w, http.StatusInternalServerError, ErrJobFailed, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrJobFailed, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]string{"jobId": jobID})
}

// ---- Jobs ----

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	if s.Jobs == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Jobs service not initialized", nil)
		return
	}
	limit, cursor, _ := parsePagination(r)
	statusFilter := r.URL.Query().Get("status")
	list, next, err := s.Jobs.List(limit, cursor, statusFilter)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteList(w, list, len(list), next)
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	if s.Jobs == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Jobs service not initialized", nil)
		return
	}
	id := r.PathValue("id")
	job, err := s.Jobs.Get(id)
	if err != nil {
		WriteError(w, http.StatusNotFound, ErrNotFound, "Job not found", nil)
		return
	}
	WriteJSON(w, http.StatusOK, job)
}

// ---- Pages ----

func (s *Server) handleListPages(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Wiki service not initialized", nil)
		return
	}
	limit, cursor, sortField := parsePagination(r)
	list, next, err := s.Wiki.ListPages(limit, cursor, sortField)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteList(w, list, len(list), next)
}

func (s *Server) handleCreatePage(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Wiki service not initialized", nil)
		return
	}
	var req wiki.CreatePageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "Invalid JSON", nil)
		return
	}
	page, err := s.Wiki.CreatePage(req)
	if err != nil {
		if strings.Contains(err.Error(), "slug") || strings.Contains(err.Error(), "validation") {
			WriteError(w, http.StatusBadRequest, ErrValidationFailed, err.Error(), nil)
			return
		}
		if strings.Contains(err.Error(), "exists") {
			WriteError(w, http.StatusConflict, ErrConflict, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusCreated, page)
}

func (s *Server) handleGetPage(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Wiki service not initialized", nil)
		return
	}
	slug := r.PathValue("slug")
	page, err := s.Wiki.GetPage(slug)
	if err != nil {
		WriteError(w, http.StatusNotFound, ErrNotFound, "Page not found", nil)
		return
	}
	WriteJSON(w, http.StatusOK, page)
}

func (s *Server) handleUpdatePage(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Wiki service not initialized", nil)
		return
	}
	slug := r.PathValue("slug")
	var req wiki.UpdatePageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "Invalid JSON", nil)
		return
	}
	page, err := s.Wiki.UpdatePage(slug, req)
	if err != nil {
		if strings.Contains(err.Error(), "conflict") || strings.Contains(err.Error(), "revision") {
			WriteError(w, http.StatusConflict, ErrConflict, err.Error(), nil)
			return
		}
		if strings.Contains(err.Error(), "not found") {
			WriteError(w, http.StatusNotFound, ErrNotFound, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusOK, page)
}

func (s *Server) handleDeletePage(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Wiki service not initialized", nil)
		return
	}
	slug := r.PathValue("slug")
	err := s.Wiki.DeletePage(slug)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			WriteError(w, http.StatusNotFound, ErrNotFound, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Special Wiki Docs ----

func (s *Server) handleGetSpecialDoc(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Wiki service not initialized", nil)
		return
	}
	name := r.PathValue("name")
	if !wiki.IsValidSpecialDoc(name) {
		WriteError(w, http.StatusNotFound, ErrNotFound, fmt.Sprintf("Unknown special doc: %s", name), nil)
		return
	}
	doc, err := s.Wiki.GetSpecialDoc(name)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusOK, doc)
}

func (s *Server) handlePutSpecialDoc(w http.ResponseWriter, r *http.Request) {
	if s.Wiki == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Wiki service not initialized", nil)
		return
	}
	name := r.PathValue("name")
	if !wiki.IsValidSpecialDoc(name) {
		WriteError(w, http.StatusNotFound, ErrNotFound, fmt.Sprintf("Unknown special doc: %s", name), nil)
		return
	}
	if name == "log" {
		WriteError(w, http.StatusConflict, ErrConflict, "log is read-only", nil)
		return
	}
	var req wiki.UpdateSpecialDocRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "Invalid JSON", nil)
		return
	}
	doc, err := s.Wiki.UpdateSpecialDoc(name, req)
	if err != nil {
		if strings.Contains(err.Error(), "conflict") || strings.Contains(err.Error(), "revision") {
			WriteError(w, http.StatusConflict, ErrConflict, err.Error(), nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, ErrStorageError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusOK, doc)
}

// ---- Search ----

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if s.Search == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Search service not initialized", nil)
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "q parameter is required", nil)
		return
	}
	limit, cursor, _ := parsePagination(r)
	results, next, err := s.Search.Search(q, limit, cursor)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, err.Error(), nil)
		return
	}
	WriteList(w, results, len(results), next)
}

// ---- Graph ----

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	if s.Graph == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Graph service not initialized", nil)
		return
	}
	g, err := s.Graph.Build()
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusOK, g)
}

// ---- Chat ----

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	if s.Chat == nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, "Chat service not initialized", nil)
		return
	}
	var req chat.ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "Invalid JSON", nil)
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		WriteError(w, http.StatusBadRequest, ErrValidationFailed, "message is required", nil)
		return
	}
	resp, err := s.Chat.Ask(r.Context(), req)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, ErrInternalError, err.Error(), nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

// ---- Helpers ----

func parsePagination(r *http.Request) (limit int, cursor string, sort string) {
	limit = 20
	if l := r.URL.Query().Get("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 {
			limit = v
		}
	}
	if limit > 100 {
		limit = 100
	}
	cursor = r.URL.Query().Get("cursor")
	sort = r.URL.Query().Get("sort")
	return
}
