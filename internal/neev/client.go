package neev

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"projectdoc/internal/config"
	"projectdoc/internal/tokens"
)

type Client struct {
	cfg    config.Config
	http   *http.Client
	budget Budget
	limit  *limiter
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
	return &Client{
		cfg:   cfg,
		http:  newHTTPClient(cfg),
		limit: &limiter{rpm: cfg.RequestsPerMinute, window: 61 * time.Second},
		budget: Budget{
			PromptTokens:     cfg.MaxPromptTokens,
			CompletionTokens: cfg.MaxCompletionToks,
			MinPromptTokens:  cfg.MinPromptTokens,
		},
	}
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
		raw, status, err := c.post(ctx, c.cfg.ChatBaseURL, "/chat/completions", c.cfg.ChatAPIKey, body)
		if err == nil && status >= 200 && status < 300 {
			var parsed chatResponse
			if uerr := json.Unmarshal(raw, &parsed); uerr != nil {
				return ChatResult{}, fmt.Errorf("decode chat response: %w", uerr)
			}
			if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
				lastErr = fmt.Errorf("neev chat returned an empty completion")
			} else {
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
			continue
		}

		if isRetryable(status, lastErr) && attempts < 8 {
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
		raw, status, err := c.post(ctx, c.cfg.EmbeddingBaseURL, "/embeddings", c.cfg.EmbeddingAPIKey, embedRequest{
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
				return nil, &NeedSplitError{Err: lastErr}
			}
			if charLimit > 400 {
				charLimit = charLimit / 2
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
		Message Message `json:"message"`
	} `json:"choices"`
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
}

// post sends one request, waiting out HTTP 429 rate limits and resending
// the same body.
func (c *Client) post(ctx context.Context, base, path, apiKey string, payload any) ([]byte, int, error) {
	if base == "" {
		return nil, 0, fmt.Errorf("neev base URL is empty")
	}
	url := base + path
	if !strings.HasSuffix(base, "/v1") && !strings.Contains(base, "/v1/") {
		url = strings.TrimRight(base, "/") + "/v1" + path
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	cost := tokens.Estimate(string(buf))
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
		raw, status, header, err := c.send(ctx, url, apiKey, buf)
		if err != nil {
			return nil, status, explainCertError(err)
		}
		if status == http.StatusTooManyRequests && waits < maxRateLimitWaits {
			c.limit.pause(apiKey, retryAfter(header, waits, c.limit.window))
			continue
		}
		if status >= 200 && status < 300 {
			c.limit.observe(apiKey, header)
		}
		return raw, status, nil
	}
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
	msg := strings.TrimSpace(string(raw))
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
