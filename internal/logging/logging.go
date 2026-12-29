// Package logging sets up structured logs for ProjectDoc and keeps
// credentials out of them.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const maxLogBytes = 20 << 20

var (
	mu      sync.RWMutex
	secrets []string

	bearerRe = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	skRe     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)
)

// AddSecrets registers values that must never appear in logs.
func AddSecrets(values ...string) {
	mu.Lock()
	defer mu.Unlock()
	for _, v := range values {
		if v = strings.TrimSpace(v); len(v) >= 6 {
			secrets = append(secrets, v)
		}
	}
}

// Redact masks registered secrets and common credential shapes.
func Redact(s string) string {
	mu.RLock()
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, "[REDACTED]")
	}
	mu.RUnlock()
	s = bearerRe.ReplaceAllString(s, "${1}[REDACTED]")
	return skRe.ReplaceAllString(s, "[REDACTED]")
}

// SafeURL drops credentials and query parameters from a URL.
func SafeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid url)"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// New returns a text logger that redacts every message and value.
func New(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch a.Value.Kind() {
			case slog.KindString:
				a.Value = slog.StringValue(Redact(a.Value.String()))
			case slog.KindAny:
				a.Value = slog.StringValue(Redact(fmt.Sprint(a.Value.Any())))
			}
			return a
		},
	}))
}

func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("unknown log level %q: use debug, info, warn or error", s)
}

// Setup installs the default logger. Logs go to stderr and, unless file is
// empty or "off", are appended to file. A file over 20 MB is moved to
// file+".1" at startup.
func Setup(level, file string) (func(), error) {
	lvl, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	var w io.Writer = os.Stderr
	closeFn := func() {}
	var fileErr error
	if file != "" && !strings.EqualFold(file, "off") {
		f, err := openFile(file)
		if err != nil {
			fileErr = err
		} else {
			w = io.MultiWriter(os.Stderr, f)
			closeFn = func() { _ = f.Close() }
		}
	}
	slog.SetDefault(New(w, lvl))
	if fileErr != nil {
		slog.Warn("cannot open log file; logging to the terminal only", "file", file, "error", fileErr)
	}
	return closeFn, nil
}

func openFile(file string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	if st, err := os.Stat(file); err == nil && st.Size() > maxLogBytes {
		_ = os.Rename(file, file+".1")
	}
	return os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

type ctxKey struct{}

// With returns a context carrying a logger with extra attributes.
func With(ctx context.Context, args ...any) context.Context {
	return context.WithValue(ctx, ctxKey{}, From(ctx).With(args...))
}

// From returns the context's logger or the default one.
func From(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}
