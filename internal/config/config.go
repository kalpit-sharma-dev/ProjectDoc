package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings for Neev and the documentation pipeline.
// Secret values are read from the environment and never logged.
type Config struct {
	ChatBaseURL       string
	ChatURLExact      bool
	ChatAPIKey        string
	ChatModel         string
	EmbeddingBaseURL  string
	EmbeddingURLExact bool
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
	MaxUploadBytes    int64
	MaxFiles          int
	MaxFileBytes      int64
	OutputRoot        string
	GitHubToken       string

	TLSFingerprint    string
	TLSCAFile         string
	TrustFile         string
	RequestsPerMinute int
	JobTimeout        time.Duration
	LogLevel          string
	LogFile           string
}

func Load() Config {
	cfg := Config{
		ChatBaseURL:       strings.TrimRight(strings.TrimSpace(os.Getenv("NEEV_CHAT_BASE_URL")), "/"),
		ChatAPIKey:        os.Getenv("NEEV_CHAT_API_KEY"),
		ChatModel:         envOr("NEEV_CHAT_MODEL", "neev-chat"),
		EmbeddingBaseURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("NEEV_EMBEDDING_BASE_URL")), "/"),
		EmbeddingAPIKey:   os.Getenv("NEEV_EMBEDDING_API_KEY"),
		EmbeddingModel:    envOr("NEEV_EMBEDDING_MODEL", "neev-embedding"),
		OrgID:             os.Getenv("NEEV_ORG_ID"),
		ProjectID:         os.Getenv("NEEV_PROJECT_ID"),
		MaxPromptTokens:   envInt("NEEV_MAX_PROMPT_TOKENS", 12000),
		MaxCompletionToks: envInt("NEEV_MAX_COMPLETION_TOKENS", 2500),
		MinPromptTokens:   envInt("NEEV_MIN_PROMPT_TOKENS", 800),
		HTTPTimeout:       time.Duration(envInt("NEEV_HTTP_TIMEOUT_SECONDS", 120)) * time.Second,
		ListenAddr:        envOr("PROJECTDOC_ADDR", "127.0.0.1:43147"),
		MaxUploadBytes:    int64(envInt("PROJECTDOC_MAX_UPLOAD_MB", 40)) * 1024 * 1024,
		MaxFiles:          envInt("PROJECTDOC_MAX_FILES", 8000),
		MaxFileBytes:      int64(envInt("PROJECTDOC_MAX_FILE_KB", 512)) * 1024,
		OutputRoot:        envOr("PROJECTDOC_OUTPUT_ROOT", "out"),
		GitHubToken:       os.Getenv("GITHUB_TOKEN"),

		TLSFingerprint:    strings.TrimSpace(os.Getenv("NEEV_TLS_FINGERPRINT")),
		TLSCAFile:         strings.TrimSpace(os.Getenv("NEEV_TLS_CA_FILE")),
		RequestsPerMinute: envInt("NEEV_REQUESTS_PER_MINUTE", 0),
		LogLevel:          envOr("PROJECTDOC_LOG_LEVEL", "info"),
		LogFile:           envOr("PROJECTDOC_LOG_FILE", "logs/projectdoc.log"),
	}
	if cfg.EmbeddingAPIKey == "" {
		cfg.EmbeddingAPIKey = cfg.ChatAPIKey
	}
	if cfg.EmbeddingBaseURL == "" {
		cfg.EmbeddingBaseURL = strings.TrimSuffix(cfg.ChatBaseURL, "/chat/completions")
	}
	if u := strings.TrimSpace(os.Getenv("NEEV_CHAT_URL")); u != "" {
		cfg.ChatBaseURL, cfg.ChatURLExact = u, true
	}
	if u := strings.TrimSpace(os.Getenv("NEEV_EMBEDDING_URL")); u != "" {
		cfg.EmbeddingBaseURL, cfg.EmbeddingURLExact = u, true
	}
	cfg.TrustFile = envOr("NEEV_TLS_TRUST_FILE", defaultTrustFile())
	cfg.Mock = envBool("PROJECTDOC_MOCK", false) || cfg.ChatBaseURL == ""
	// Live gateways often rate-limit, so a real run gets a longer deadline.
	jobMinutes := 180
	if cfg.Mock {
		jobMinutes = 45
	}
	if v := envInt("PROJECTDOC_JOB_TIMEOUT_MINUTES", 0); v > 0 {
		jobMinutes = v
	}
	cfg.JobTimeout = time.Duration(jobMinutes) * time.Minute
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

// defaultTrustFile keeps approved certificates in the user's config folder,
// outside any repository being analysed.
func defaultTrustFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "projectdoc", "trusted-certs.json")
}
