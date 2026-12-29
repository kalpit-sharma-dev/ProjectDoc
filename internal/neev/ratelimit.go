package neev

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"projectdoc/internal/logging"
)

const maxRateLimitWaits = 4

type logKey struct{}

// WithLogger returns a context whose Neev calls report rate-limit waits.
func WithLogger(ctx context.Context, logf func(string)) context.Context {
	return context.WithValue(ctx, logKey{}, logf)
}

func logTo(ctx context.Context, format string, args ...any) {
	if logf, ok := ctx.Value(logKey{}).(func(string)); ok && logf != nil {
		logf(fmt.Sprintf(format, args...))
	}
}

// quota tracks one API key's usage inside the gateway's one-minute window.
type quota struct {
	windowStart     time.Time
	used            int
	resumeAt        time.Time
	remainingTokens int // -1 when unknown
}

type limiter struct {
	mu     sync.Mutex
	rpm    int
	window time.Duration
	quotas map[string]*quota
}

func (l *limiter) quota(key string, now time.Time) *quota {
	if l.quotas == nil {
		l.quotas = map[string]*quota{}
	}
	q := l.quotas[key]
	if q == nil {
		q = &quota{remainingTokens: -1}
		l.quotas[key] = q
	}
	if q.windowStart.IsZero() || now.Sub(q.windowStart) >= l.window {
		q.windowStart, q.used, q.remainingTokens = now, 0, -1
	}
	return q
}

// reserve claims a request slot, or returns how long to wait first.
func (l *limiter) reserve(key string, cost int) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	q := l.quota(key, now)
	if now.Before(q.resumeAt) {
		return q.resumeAt.Sub(now)
	}
	overRequests := l.rpm > 0 && q.used >= l.rpm
	overTokens := q.used > 0 && q.remainingTokens >= 0 && cost > q.remainingTokens
	if overRequests || overTokens {
		q.resumeAt = q.windowStart.Add(l.window)
		q.windowStart = q.resumeAt
		q.used, q.remainingTokens = 0, -1
		return q.resumeAt.Sub(now)
	}
	q.used++
	return 0
}

func (l *limiter) pause(key string, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	q := l.quota(key, time.Now())
	q.resumeAt = time.Now().Add(d)
	q.windowStart = q.resumeAt
	q.used, q.remainingTokens = 0, -1
}

// observe reads the quota headers LiteLLM-style gateways return.
func (l *limiter) observe(key string, h http.Header) {
	requests, okReq := headerInt(h, "x-ratelimit-api_key-remaining-requests", "x-ratelimit-remaining-requests")
	toks, okTok := headerInt(h, "x-ratelimit-api_key-remaining-tokens", "x-ratelimit-remaining-tokens")
	if !okReq && !okTok {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	q := l.quota(key, now)
	if okTok {
		if limit, _ := headerInt(h, "x-ratelimit-api_key-limit-tokens", "x-ratelimit-limit-tokens"); toks > 0 || limit > 0 {
			q.remainingTokens = max(toks, 0)
		}
	}
	if limit, ok := headerInt(h, "x-ratelimit-api_key-limit-requests", "x-ratelimit-limit-requests"); ok && limit <= 0 {
		okReq = false
	}
	if okReq && requests <= 0 {
		q.resumeAt = q.windowStart.Add(l.window)
		q.windowStart = q.resumeAt
		q.used, q.remainingTokens = 0, -1
	}
}

func headerInt(h http.Header, names ...string) (int, bool) {
	for _, n := range names {
		if v := strings.TrimSpace(h.Get(n)); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return int(f), true
			}
		}
	}
	return 0, false
}

func retryAfter(h http.Header, attempt int, window time.Duration) time.Duration {
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		var d time.Duration
		if secs, err := strconv.ParseFloat(v, 64); err == nil {
			d = time.Duration(secs * float64(time.Second))
		} else if at, err := http.ParseTime(v); err == nil {
			d = time.Until(at)
		}
		if d > 0 {
			if d > 2*time.Minute {
				d = 2 * time.Minute
			}
			return d
		}
	}
	switch attempt {
	case 0:
		return window / 4
	case 1:
		return window / 2
	default:
		return window
	}
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	logging.From(ctx).Warn("waiting for neev rate limit", "wait", d.Round(time.Millisecond))
	logTo(ctx, "Neev rate limit reached; waiting %s before the next request", d.Round(time.Second))
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
