package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/chat"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/config"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/graph"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/httpapi"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/ingest"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/jobs"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/llm"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/search"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/sources"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/storage"
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/wiki"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	port := envOrDefault("PORT", "3000")
	dataDir := envOrDefault("DATA_DIR", "/data")
	publicDir := os.Getenv("PUBLIC_DIR")
	maxUpload := envOrDefaultInt("MAX_UPLOAD_BYTES", sources.DefaultMaxUploadBytes)

	// Step 1: Initialize storage
	store, err := storage.New(dataDir)
	if err != nil {
		log.Fatalf("Failed to initialize storage: %v", err)
	}
	log.Printf("Storage initialized at %s", store.DataDir())

	// Step 2: Initialize services
	configSvc := config.NewService(store)
	wikiSvc := wiki.NewService(store)
	srcSvc := sources.NewService(store, int64(maxUpload))
	jobSvc := jobs.NewService(store, srcSvc)
	searchSvc := search.NewService(wikiSvc)
	graphSvc := graph.NewService(wikiSvc)

	// Step 3: Startup recovery - mark interrupted jobs
	recovered := jobSvc.RecoverInterruptedJobs()
	if recovered > 0 {
		log.Printf("Recovered %d interrupted jobs", recovered)
	}

	// Step 4: Build server
	srv := httpapi.NewServer(store, publicDir)
	srv.Config = configSvc
	srv.Sources = srcSvc
	srv.Wiki = wikiSvc
	srv.Jobs = jobSvc
	srv.Search = searchSvc
	srv.Graph = graphSvc

	// LLM client accessor
	llmFn := func() llm.Client {
		return srv.LLM
	}
	srv.Ingest = ingest.NewService(store, srcSvc, wikiSvc, jobSvc, llmFn)
	srv.Chat = chat.NewService(wikiSvc, searchSvc, llmFn)

	// Try to build initial LLM client
	srv.RebuildLLMClientPublic()

	// Step 5: Start HTTP server with graceful shutdown
	httpServer := &http.Server{
		Addr:         ":" + port,
		Handler:      srv,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 120 * time.Second,
	}

	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("km-wiki server listening on :%s", port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	<-done
	log.Println("Shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("Graceful shutdown failed: %v", err)
	}
	log.Println("Server stopped")
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envOrDefaultInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
