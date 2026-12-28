package tokens

import "unicode/utf8"

// Estimate returns a conservative token count. Bank gateways rarely ship the
// model tokenizer, so we over-count: roughly one token per three Unicode runes,
// plus a small overhead for message framing.
func Estimate(s string) int {
	if s == "" {
		return 0
	}
	runes := utf8.RuneCountInString(s)
	n := (runes + 2) / 3
	if n < 1 {
		return 1
	}
	return n
}

func EstimateMessages(parts ...string) int {
	total := 8
	for _, p := range parts {
		total += Estimate(p) + 4
	}
	return total
}

// Truncate cuts s so Estimate(result) stays within maxTokens.
func Truncate(s string, maxTokens int) string {
	if maxTokens <= 0 {
		return ""
	}
	if Estimate(s) <= maxTokens {
		return s
	}
	runes := []rune(s)
	// Inverse of the conservative estimator, with a safety margin.
	keep := maxTokens * 3
	if keep > len(runes) {
		keep = len(runes)
	}
	for keep > 0 && Estimate(string(runes[:keep])) > maxTokens {
		keep -= 16
		if keep < 0 {
			keep = 0
		}
	}
	if keep <= 0 {
		return ""
	}
	out := string(runes[:keep])
	return out + "\n\n[truncated to fit Neev token budget]"
}
