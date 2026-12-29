package neev

import (
	"strings"
	"unicode/utf8"
)

func shouldShrink(status int, raw []byte, err error) bool {
	text := strings.ToLower(string(raw))
	if err != nil {
		text += " " + strings.ToLower(err.Error())
	}
	limitish := containsAny(text,
		"token", "context length", "context_length", "maximum context",
		"too many tokens", "prompt is too long", "request too large",
		"payload too large", "max_tokens", "maximum tokens", "limit",
		"exceed", "too long", "input too large", "reduce the length",
	)
	if status == 413 {
		return true
	}
	if status == 400 {
		// User asked to shrink on limit or 400. Auth-shaped 400s are excluded
		// by isAuthError before this function is consulted by callers... still
		// avoid shrinking on obvious schema mistakes that will never succeed.
		if containsAny(text, "invalid api key", "unauthorized", "model not found", "unknown model") {
			return false
		}
		return true
	}
	if status == 429 {
		// Reached only after waiting out the rate limit. Shrinking helps only
		// when one request is larger than the whole token quota.
		return containsAny(text, "token", "tpm")
	}
	return limitish && (status == 422 || status == 500)
}

func isAuthError(status int, raw []byte) bool {
	if status == 401 || status == 403 {
		return true
	}
	text := strings.ToLower(string(raw))
	return status == 400 && containsAny(text, "invalid api key", "unauthorized", "authentication")
}

func isRetryable(status int, err error) bool {
	if err != nil && status == 0 {
		return true
	}
	return status == 408 || status == 500 || status == 502 || status == 503 || status == 504
}

func containsAny(text string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(text, n) {
			return true
		}
	}
	return false
}

func trimChars(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
