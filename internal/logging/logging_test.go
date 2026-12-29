package logging

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoggerRedactsSecrets(t *testing.T) {
	AddSecrets("super-secret-value")
	var buf bytes.Buffer
	l := New(&buf, slog.LevelInfo)
	l.Debug("hidden")
	l.With("job", "abc").Error("failed with super-secret-value",
		"error", errors.New("Authorization: Bearer abcdefgh12345"), "body", "key sk-abcdefghij")
	out := buf.String()
	for _, bad := range []string{"hidden", "super-secret-value", "abcdefgh12345", "sk-abcdefghij"} {
		if strings.Contains(out, bad) {
			t.Fatalf("log contains %q: %s", bad, out)
		}
	}
	if !strings.Contains(out, "job=abc") {
		t.Fatalf("missing attribute: %s", out)
	}
}

func TestSetupWritesFile(t *testing.T) {
	prev := slog.Default()
	defer slog.SetDefault(prev)
	file := filepath.Join(t.TempDir(), "logs", "app.log")
	done, err := Setup("warn", file)
	if err != nil {
		t.Fatal(err)
	}
	slog.Warn("to file")
	done()
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), "to file") {
		t.Fatalf("log file content: %q", b)
	}
	if _, err := Setup("loud", ""); err == nil {
		t.Fatal("expected invalid level error")
	}
}

func TestSafeURL(t *testing.T) {
	if got := SafeURL("https://u:p@host/v1?key=1"); got != "https://host/v1" {
		t.Fatal(got)
	}
}
