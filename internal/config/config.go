package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings for Neev and the documentation pipeline.
// Secret values are read from the environment and never logged.
type Config struct {
	ChatBaseURL       string
	ChatAPIKey        string
	ChatModel         string
	EmbeddingBaseURL  string
	EmbeddingAPIKey   string
	EmbeddingModel    string
	OrgID             string
	ProjectID         string
	MaxPromptTokens   int
	MaxCompletionToks int
	MinPromptTokens   int
	HTTPTimeout       time.Duration
	Mock              bool
	ListenAddr        string
	AllowLocalPaths   bool
	MaxUploadBytes    int64
	MaxFiles          int
	MaxFileBytes      int64
	OutputRoot        string
}

func Load() Config {
	cfg := Config{
		ChatBaseURL:       strings.TrimRight(os.Getenv("NEEV_CHAT_BASE_URL"), "/"),
		ChatAPIKey:        os.Getenv("NEEV_CHAT_API_KEY"),
		ChatModel:         envOr("NEEV_CHAT_MODEL", "neev-chat"),
		EmbeddingBaseURL:  strings.TrimRight(os.Getenv("NEEV_EMBEDDING_BASE_URL"), "/"),
		EmbeddingAPIKey:   os.Getenv("NEEV_EMBEDDING_API_KEY"),
		EmbeddingModel:    envOr("NEEV_EMBEDDING_MODEL", "neev-embedding"),
		OrgID:             os.Getenv("NEEV_ORG_ID"),
		ProjectID:         os.Getenv("NEEV_PROJECT_ID"),
		MaxPromptTokens:   envInt("NEEV_MAX_PROMPT_TOKENS", 12000),
		MaxCompletionToks: envInt("NEEV_MAX_COMPLETION_TOKENS", 2500),
		MinPromptTokens:   envInt("NEEV_MIN_PROMPT_TOKENS", 800),
		HTTPTimeout:       time.Duration(envInt("NEEV_HTTP_TIMEOUT_SECONDS", 120)) * time.Second,
		ListenAddr:        envOr("PROJECTDOC_ADDR", "127.0.0.1:43147"),
		AllowLocalPaths:   envBool("PROJECTDOC_ALLOW_LOCAL_PATHS", true),
		MaxUploadBytes:    int64(envInt("PROJECTDOC_MAX_UPLOAD_MB", 40)) * 1024 * 1024,
		MaxFiles:          envInt("PROJECTDOC_MAX_FILES", 8000),
		MaxFileBytes:      int64(envInt("PROJECTDOC_MAX_FILE_KB", 512)) * 1024,
		OutputRoot:        envOr("PROJECTDOC_OUTPUT_ROOT", "out"),
	}
	if cfg.EmbeddingAPIKey == "" {
		cfg.EmbeddingAPIKey = cfg.ChatAPIKey
	}
	if cfg.EmbeddingBaseURL == "" {
		cfg.EmbeddingBaseURL = cfg.ChatBaseURL
	}
	cfg.Mock = envBool("PROJECTDOC_MOCK", false) || cfg.ChatBaseURL == ""
	return cfg
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes"
}
