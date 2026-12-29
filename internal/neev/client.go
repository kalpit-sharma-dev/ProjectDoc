package neev

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"projectdoc/internal/config"
	"projectdoc/internal/logging"
	"projectdoc/internal/tokens"
)

type Client struct {
	cfg    config.Config
	http   *http.Client
	budget Budget
	limit  *limiter
	store  *trustStore
}

type Budget struct {
	PromptTokens     int
	CompletionTokens int
	MinPromptTokens  int
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatResult struct {
	Content          string
	PromptTokens     int
	CompletionTokens int
	Attempts         int
	Reductions       int
}

func New(cfg config.Config) *Client {
	logging.AddSecrets(cfg.ChatAPIKey, cfg.EmbeddingAPIKey)
	c := &Client{
		cfg:   cfg,
		http:  newHTTPClient(cfg),
		limit: &limiter{rpm: cfg.RequestsPerMinute, window: minRateLimitWait},
		budget: Budget{
			PromptTokens:     cfg.MaxPromptTokens,
			CompletionTokens: cfg.MaxCompletionToks,
			MinPromptTokens:  cfg.MinPromptTokens,
		},
	}
	if cfg.TrustFile != "" && cfg.TLSFingerprint == "" && cfg.TLSCAFile == "" {
		store, err := newTrustStore(cfg)
		if err != nil {
			c.http.Transport = failTransport{err}
			return c
		}
		c.store = store
		c.http.Transport = store
		c.http.CheckRedirect = store.checkRedirect
	}
	return c
}

func (c *Client) Budget() Budget { return c.budget }

func (c *Client) Chat(ctx context.Context, system, user string) (ChatResult, error) {
	var lastErr error
	attempts := 0
	reductions := 0
	promptBudget := c.budget.PromptTokens
	completionBudget := c.budget.CompletionTokens

	for {
		attempts++
		fittedSystem, fittedUser := fitPrompt(system, user, promptBudget)
		body := chatRequest{
			Model:       c.cfg.ChatModel,
			Temperature: 0.2,
			MaxTokens:   completionBudget,
			Messages: []Message{
				{Role: "system", Content: fittedSystem},
				{Role: "user", Content: fittedUser},
			},
		}
		raw, status, err := c.post(ctx, ChatEndpoint(c.cfg), c.cfg.ChatAPIKey, body)
		if err == nil && status >= 200 && status < 300 {
			var parsed chatResponse
			if uerr := json.Unmarshal(raw, &parsed); uerr != nil {
				return ChatResult{}, fmt.Errorf("decode chat response: %w", uerr)
			}
			if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
				lastErr = fmt.Errorf("neev chat returned an empty completion")
				reason := ""
				if len(parsed.Choices) > 0 {
					reason = parsed.Choices[0].FinishReason
				}
				logging.From(ctx).Warn("neev chat returned an empty completion", "attempt", attempts, "finish_reason", reason)
			} else {
				logging.From(ctx).Info("neev chat completed", "attempt", attempts, "reductions", reductions,
					"prompt_tokens", parsed.Usage.PromptTokens, "completion_tokens", parsed.Usage.CompletionTokens,
					"finish_reason", parsed.Choices[0].FinishReason)
				if parsed.Choices[0].FinishReason == "length" {
					logTo(ctx, "Warning: the model hit its output limit, so this document may be cut short. Raise NEEV_MAX_COMPLETION_TOKENS if needed.")
				}
				// Recover a little budget after a successful call so later phases
				// are not stuck at the smallest window.
				if promptBudget < c.budget.PromptTokens {
					promptBudget = min(c.budget.PromptTokens, promptBudget+promptBudget/5)
				}
				c.budget.PromptTokens = max(c.budget.MinPromptTokens, promptBudget)
				return ChatResult{
					Content:          parsed.Choices[0].Message.Content,
					PromptTokens:     tokens.EstimateMessages(fittedSystem, fittedUser),
					CompletionTokens: tokens.Estimate(parsed.Choices[0].Message.Content),
					Attempts:         attempts,
					Reductions:       reductions,
				}, nil
			}
		} else {
			lastErr = apiError("chat", status, raw, err)
		}

		if isAuthError(status, raw) || isCertError(err) || ctx.Err() != nil {
			return ChatResult{Attempts: attempts, Reductions: reductions}, lastErr
		}

		if shouldShrink(status, raw, lastErr) {
			nextPrompt, nextCompletion, ok := shrink(promptBudget, completionBudget, c.budget.MinPromptTokens)
			if !ok {
				return ChatResult{Attempts: attempts, Reductions: reductions}, fmt.Errorf("neev rejected the request after reducing tokens to the minimum budget: %w", lastErr)
			}
			promptBudget = nextPrompt
			completionBudget = nextCompletion
			c.budget.PromptTokens = promptBudget
			c.budget.CompletionTokens = completionBudget
			reductions++
			logging.From(ctx).Warn("reducing chat token budget", "attempt", attempts, "status", status,
				"prompt_budget", promptBudget, "completion_budget", nextCompletion)
			logTo(ctx, "Neev rejected the chat request (HTTP %d); retrying with a smaller budget of %d prompt tokens", status, promptBudget)
			continue
		}

		if isRetryable(status, lastErr) && attempts < 8 {
			logRetry(ctx, "chat", attempts, status)
			sleep(ctx, attempts)
			continue
		}
		return ChatResult{Attempts: attempts, Reductions: reductions}, lastErr
	}
}

func (c *Client) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	batch := append([]string(nil), inputs...)
	charLimit := 6000
	attempts := 0
	for {
		attempts++
		trimmed := make([]string, len(batch))
		for i, s := range batch {
			trimmed[i] = trimChars(s, charLimit)
		}
		raw, status, err := c.post(ctx, EmbeddingEndpoint(c.cfg), c.cfg.EmbeddingAPIKey, embedRequest{
			Model: c.cfg.EmbeddingModel,
			Input: trimmed,
		})
		if err == nil && status >= 200 && status < 300 {
			var parsed embedResponse
			if uerr := json.Unmarshal(raw, &parsed); uerr != nil {
				return nil, fmt.Errorf("decode embedding response: %w", uerr)
			}
			if len(parsed.Data) != len(trimmed) {
				return nil, fmt.Errorf("embedding count mismatch: got %d want %d", len(parsed.Data), len(trimmed))
			}
			logging.From(ctx).Debug("neev embeddings completed", "inputs", len(parsed.Data),
				"dimensions", len(parsed.Data[0].Embedding), "total_tokens", parsed.Usage.TotalTokens)
			out := make([][]float32, len(parsed.Data))
			for _, item := range parsed.Data {
				if item.Index < 0 || item.Index >= len(out) {
					return nil, fmt.Errorf("embedding index out of range: %d", item.Index)
				}
				out[item.Index] = item.Embedding
			}
			return out, nil
		}
		lastErr := apiError("embeddings", status, raw, err)
		if isAuthError(status, raw) || isCertError(err) || ctx.Err() != nil {
			return nil, lastErr
		}
		if shouldShrink(status, raw, lastErr) {
			// Halve a large batch first; trimming every input would lose content.
			if len(batch) > 4 {
				logging.From(ctx).Warn("splitting embedding batch", "inputs", len(batch), "status", status)
				logTo(ctx, "Neev rejected an embedding batch of %d (HTTP %d); retrying with smaller batches", len(batch), status)
				return nil, &NeedSplitError{Err: lastErr}
			}
			if charLimit > 400 {
				charLimit = charLimit / 2
				logging.From(ctx).Warn("shortening embedding inputs", "attempt", attempts, "status", status, "max_chars", charLimit)
				logTo(ctx, "Neev rejected an embedding request (HTTP %d); retrying with inputs cut to %d characters", status, charLimit)
				continue
			}
			if len(batch) > 1 {
				// Caller batches; signal by embedding the first half only is wrong.
				// Reduce to single-item calls by returning a typed error.
				return nil, &NeedSplitError{Err: lastErr}
			}
			return nil, lastErr
		}
		if isRetryable(status, lastErr) && attempts < 8 {
			logRetry(ctx, "embeddings", attempts, status)
			sleep(ctx, attempts)
			continue
		}
		return nil, lastErr
	}
}

type NeedSplitError struct{ Err error }

func (e *NeedSplitError) Error() string { return e.Err.Error() }
func (e *NeedSplitError) Unwrap() error { return e.Err }

type chatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature float64   `json:"temperature"`
	MaxTokens   int       `json:"max_tokens"`
}

type chatResponse struct {
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage usage `json:"usage"`
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// UnmarshalJSON ignores unexpected shapes, since usage is only for logs.
func (u *usage) UnmarshalJSON(b []byte) error {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	get := func(k string) int { f, _ := m[k].(float64); return int(f) }
	u.PromptTokens, u.CompletionTokens, u.TotalTokens = get("prompt_tokens"), get("completion_tokens"), get("total_tokens")
	return nil
}

func logRetry(ctx context.Context, kind string, attempt, status int) {
	logging.From(ctx).Warn("retrying neev request", "api", kind, "attempt", attempt, "status", status)
	cause := "a network error"
	if status != 0 {
		cause = fmt.Sprintf("HTTP %d", status)
	}
	logTo(ctx, "Neev %s request failed with %s; retrying (attempt %d of 8)", kind, cause, attempt+1)
}

type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage usage `json:"usage"`
}

// ChatEndpoint returns the URL chat requests are sent to.
func ChatEndpoint(cfg config.Config) string {
	return endpoint(cfg.ChatBaseURL, "/chat/completions", cfg.ChatURLExact)
}

// EmbeddingEndpoint returns the URL embedding requests are sent to.
func EmbeddingEndpoint(cfg config.Config) string {
	return endpoint(cfg.EmbeddingBaseURL, "/embeddings", cfg.EmbeddingURLExact)
}

// endpoint appends path to base exactly as configured. No version segment
// such as /v1 is inserted, and a base that already ends in path is kept.
func endpoint(base, path string, exact bool) string {
	if base == "" || exact {
		return base
	}
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, path) {
		return base
	}
	return base + path
}

// post sends one request, waiting out HTTP 429 rate limits and resending
// the same body.
func (c *Client) post(ctx context.Context, url, apiKey string, payload any) ([]byte, int, error) {
	if url == "" {
		return nil, 0, fmt.Errorf("neev base URL is empty")
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	cost := tokens.Estimate(string(buf))
	logger := logging.From(ctx).With("url", logging.SafeURL(url))
	switch p := payload.(type) {
	case chatRequest:
		logger = logger.With("model", p.Model, "max_tokens", p.MaxTokens)
	case embedRequest:
		logger = logger.With("model", p.Model, "inputs", len(p.Input))
	}
	for waits := 0; ; waits++ {
		for {
			d := c.limit.reserve(apiKey, cost)
			if d <= 0 {
				break
			}
			if err := wait(ctx, d); err != nil {
				return nil, 0, err
			}
		}
		logger.Debug("sending neev request", "request_bytes", len(buf), "estimated_tokens", cost)
		start := time.Now()
		raw, status, header, err := c.send(ctx, url, apiKey, buf)
		took := time.Since(start).Round(time.Millisecond)
		if err != nil {
			err = explainCertError(err)
			logger.Error("neev request failed", "duration", took, "request_bytes", len(buf), "error", err)
			return nil, status, err
		}
		logResponse(ctx, logger, status, took, len(buf), raw, header)
		if status == http.StatusTooManyRequests && waits < maxRateLimitWaits {
			c.limit.pause(apiKey, retryAfter(header, c.limit.window))
			continue
		}
		if status >= 200 && status < 300 {
			c.limit.observe(apiKey, header)
		}
		return raw, status, nil
	}
}

// logResponse records the outcome of one call. Prompts and successful
// responses are left out because they contain source code.
func logResponse(ctx context.Context, logger *slog.Logger, status int, took time.Duration, sent int, raw []byte, h http.Header) {
	attrs := []any{"status", status, "duration", took, "request_bytes", sent, "response_bytes", len(raw)}
	if id := h.Get("x-litellm-call-id"); id != "" {
		attrs = append(attrs, "call_id", id)
	} else if id := h.Get("x-request-id"); id != "" {
		attrs = append(attrs, "request_id", id)
	}
	if v, ok := headerInt(h, "x-ratelimit-api_key-remaining-requests", "x-ratelimit-remaining-requests"); ok {
		attrs = append(attrs, "remaining_requests", v)
	}
	if v, ok := headerInt(h, "x-ratelimit-api_key-remaining-tokens", "x-ratelimit-remaining-tokens"); ok {
		attrs = append(attrs, "remaining_tokens", v)
	}
	if v := h.Get("Retry-After"); v != "" {
		attrs = append(attrs, "retry_after", v)
	}
	if status >= 200 && status < 300 {
		logger.Log(ctx, slog.LevelInfo, "neev request", attrs...)
		return
	}
	body := logging.Redact(strings.TrimSpace(string(raw)))
	attrs = append(attrs, "error_body", trimChars(body, 1000))
	logger.Log(ctx, slog.LevelWarn, "neev request rejected", attrs...)
}

func (c *Client) send(ctx context.Context, url, apiKey string, buf []byte) ([]byte, int, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return nil, 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if c.cfg.OrgID != "" {
		req.Header.Set("OrgID", c.cfg.OrgID)
	}
	if c.cfg.ProjectID != "" {
		req.Header.Set("ProjectID", c.cfg.ProjectID)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, resp.StatusCode, nil, err
	}
	return raw, resp.StatusCode, resp.Header, nil
}

func fitPrompt(system, user string, budget int) (string, string) {
	sysTok := tokens.Estimate(system)
	remain := budget - sysTok - 16
	if remain < 200 {
		system = tokens.Truncate(system, max(200, budget/3))
		remain = budget - tokens.Estimate(system) - 16
	}
	if remain < 100 {
		remain = 100
	}
	return system, tokens.Truncate(user, remain)
}

func shrink(prompt, completion, minPrompt int) (int, int, bool) {
	if prompt <= minPrompt && completion <= 256 {
		return prompt, completion, false
	}
	nextPrompt := prompt * 2 / 3
	if nextPrompt < minPrompt {
		nextPrompt = minPrompt
	}
	nextCompletion := completion * 3 / 4
	if nextCompletion < 256 {
		nextCompletion = 256
	}
	if nextPrompt == prompt && nextCompletion == completion {
		return prompt, completion, false
	}
	return nextPrompt, nextCompletion, true
}

func apiError(kind string, status int, raw []byte, err error) error {
	if err != nil {
		return fmt.Errorf("neev %s request failed: %w", kind, err)
	}
	msg := logging.Redact(strings.TrimSpace(string(raw)))
	if len(msg) > 500 {
		msg = msg[:500]
	}
	if status == 0 {
		return fmt.Errorf("neev %s request failed", kind)
	}
	return fmt.Errorf("neev %s returned HTTP %d: %s", kind, status, msg)
}

func sleep(ctx context.Context, attempt int) {
	d := time.Duration(attempt*attempt) * 400 * time.Millisecond
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
