package config

import (
	"errors"
	"os"
	"strings"

	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/storage"
)

const llmConfigPath = "config/llm.json"

type LLMConfig struct {
	Provider    string `json:"provider"`
	BaseURL     string `json:"baseUrl"`
	Model       string `json:"model"`
	APIKey      string `json:"apiKey,omitempty"`
	ClearAPIKey bool   `json:"clearApiKey,omitempty"`
}

type LLMConfigMasked struct {
	Provider      string `json:"provider"`
	BaseURL       string `json:"baseUrl"`
	Model         string `json:"model"`
	APIKeySet     bool   `json:"apiKeySet"`
	APIKeyPreview string `json:"apiKeyPreview"`
}

type Service struct {
	store *storage.Store
}

func NewService(store *storage.Store) *Service {
	return &Service{store: store}
}

func (s *Service) GetFull() (*LLMConfig, error) {
	var cfg LLMConfig
	err := s.store.ReadJSON(llmConfigPath, &cfg)
	if err != nil {
		if os.IsNotExist(err) {
			return &LLMConfig{}, nil
		}
		return nil, err
	}
	return &cfg, nil
}

func (s *Service) GetMasked() (*LLMConfigMasked, error) {
	cfg, err := s.GetFull()
	if err != nil {
		return nil, err
	}
	masked := &LLMConfigMasked{
		Provider:  cfg.Provider,
		BaseURL:   cfg.BaseURL,
		Model:     cfg.Model,
		APIKeySet: cfg.APIKey != "",
	}
	if cfg.APIKey != "" {
		masked.APIKeyPreview = maskKey(cfg.APIKey)
	}
	return masked, nil
}

func (s *Service) Save(req LLMConfig) error {
	if req.Provider != "" && req.Provider != "openai-compatible" {
		return errors.New("validation failed")
	}
	if req.BaseURL != "" && !strings.HasPrefix(req.BaseURL, "http://") && !strings.HasPrefix(req.BaseURL, "https://") {
		return errors.New("validation failed")
	}

	existing, err := s.GetFull()
	if err != nil {
		existing = &LLMConfig{}
	}

	if req.ClearAPIKey {
		existing.APIKey = ""
	} else if req.APIKey != "" {
		existing.APIKey = req.APIKey
	}

	if req.Provider != "" {
		existing.Provider = req.Provider
	}
	if req.BaseURL != "" {
		existing.BaseURL = req.BaseURL
	}
	if req.Model != "" {
		existing.Model = req.Model
	}

	return s.store.WriteJSONAtomic(llmConfigPath, existing)
}

func (s *Service) IsConfigured() bool {
	cfg, err := s.GetFull()
	if err != nil {
		return false
	}
	return cfg.APIKey != "" && cfg.BaseURL != "" && cfg.Model != ""
}

func maskKey(key string) string {
	if len(key) <= 7 {
		return "***"
	}
	return key[:3] + "..." + key[len(key)-4:]
}
