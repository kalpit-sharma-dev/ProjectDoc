package neev

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"projectdoc/internal/config"
	"projectdoc/internal/logging"
)

func selfSignedServer(t *testing.T, notAfter time.Time) (*httptest.Server, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{Country: []string{"XX"}},
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     notAfter,
		DNSNames:     []string{"gateway.internal"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[0.5]}]}`))
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, cert
}

func embedOnce(cfg config.Config) error {
	cfg.HTTPTimeout = 5 * time.Second
	_, err := New(cfg).Embed(context.Background(), []string{"x"})
	return err
}

func TestSelfSignedCertificateTrust(t *testing.T) {
	srv, cert := selfSignedServer(t, time.Now().AddDate(3, 0, 0))
	_, other := selfSignedServer(t, time.Now().AddDate(3, 0, 0))
	base := config.Config{EmbeddingBaseURL: srv.URL + "/DEV/litellm/v1"}

	s256 := sha256.Sum256(cert.Raw)
	s1 := sha1.Sum(cert.Raw)
	wrong := sha256.Sum256(other.Raw)

	start := time.Now()
	err := embedOnce(base)
	if err == nil || !strings.Contains(err.Error(), "NEEV_TLS_FINGERPRINT="+formatFingerprint(s256[:])) {
		t.Fatalf("expected guidance with fingerprint, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("certificate errors should not be retried")
	}

	for _, pin := range []string{formatFingerprint(s256[:]), formatFingerprint(s1[:])} {
		cfg := base
		cfg.TLSFingerprint = pin
		if err := embedOnce(cfg); err != nil {
			t.Fatalf("pinned certificate rejected: %v", err)
		}
	}

	cfg := base
	cfg.TLSFingerprint = formatFingerprint(wrong[:])
	if err := embedOnce(cfg); err == nil {
		t.Fatal("wrong fingerprint accepted")
	}
	cfg.TLSFingerprint = "nonsense"
	if ValidateTLS(cfg) == nil || embedOnce(cfg) == nil {
		t.Fatal("invalid fingerprint accepted")
	}

	write := func(name string, c *x509.Certificate) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg = base
	cfg.TLSCAFile = write("good.pem", cert)
	if err := embedOnce(cfg); err != nil {
		t.Fatalf("CA file certificate rejected: %v", err)
	}
	cfg.TLSCAFile = write("other.pem", other)
	if err := embedOnce(cfg); err == nil {
		t.Fatal("unrelated CA file accepted")
	}
}

func TestExpiredPinnedCertificateRejected(t *testing.T) {
	srv, cert := selfSignedServer(t, time.Now().Add(-time.Hour))
	s256 := sha256.Sum256(cert.Raw)
	err := embedOnce(config.Config{EmbeddingBaseURL: srv.URL, TLSFingerprint: formatFingerprint(s256[:])})
	if err == nil || !strings.Contains(err.Error(), "validity") {
		t.Fatalf("expected validity error, got %v", err)
	}
}

func TestRateLimitWaitsWithoutShrinking(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if len(bodies) <= 2 {
			w.Header().Set("Retry-After", "0.01")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"Rate limit exceeded for api_key. Limit type: tokens. Current limit: 50000"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	c := New(config.Config{ChatBaseURL: srv.URL, MaxPromptTokens: 4000, MaxCompletionToks: 500, MinPromptTokens: 200})
	c.limit.window = 10 * time.Millisecond
	var logs []string
	ctx := WithLogger(context.Background(), func(m string) { logs = append(logs, m) })
	res, err := c.Chat(ctx, "sys", strings.Repeat("ledger ", 2000))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reductions != 0 || len(bodies) != 3 || bodies[0] != bodies[2] {
		t.Fatalf("expected identical retries, reductions=%d calls=%d", res.Reductions, len(bodies))
	}
	if len(logs) != 2 {
		t.Fatalf("expected wait logs, got %v", logs)
	}
}

func TestQuotaHeadersPauseRequests(t *testing.T) {
	l := &limiter{window: time.Minute}
	if d := l.reserve("k", 10); d != 0 {
		t.Fatal("first request delayed")
	}
	h := http.Header{}
	h.Set("x-ratelimit-api_key-remaining-requests", "5")
	h.Set("x-ratelimit-api_key-remaining-tokens", "100")
	l.observe("k", h)
	if d := l.reserve("k", 50); d != 0 {
		t.Fatal("request within quota delayed")
	}
	if d := l.reserve("k", 500); d != time.Minute {
		t.Fatal("expected wait for token quota")
	}

	h.Set("x-ratelimit-api_key-remaining-requests", "0")
	l.reserve("other", 1)
	l.observe("other", h)
	if d := l.reserve("other", 1); d != time.Minute {
		t.Fatal("expected wait for request quota")
	}

	l = &limiter{window: time.Minute, rpm: 1}
	l.reserve("k", 1)
	if d := l.reserve("k", 1); d != time.Minute {
		t.Fatal("expected wait from configured limit")
	}
}

func TestRequestLogsOmitKeyAndPrompt(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(logging.New(&buf, slog.LevelDebug))
	defer slog.SetDefault(prev)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key test-key-123456"}`))
	}))
	defer srv.Close()
	c := New(config.Config{EmbeddingBaseURL: srv.URL, EmbeddingAPIKey: "test-key-123456", EmbeddingModel: "m1"})
	_, err := c.Embed(context.Background(), []string{"private source text"})
	if err == nil || strings.Contains(err.Error(), "test-key-123456") {
		t.Fatalf("unexpected error: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "status=401") || !strings.Contains(out, "model=m1") {
		t.Fatalf("missing request details: %s", out)
	}
	if strings.Contains(out, "test-key-123456") || strings.Contains(out, "private source text") {
		t.Fatalf("log leaked data: %s", out)
	}
}

func TestSavedCertificateApproval(t *testing.T) {
	srv, _ := selfSignedServer(t, time.Now().AddDate(3, 0, 0))
	cfg := config.Config{EmbeddingBaseURL: srv.URL, HTTPTimeout: 5 * time.Second, TrustFile: filepath.Join(t.TempDir(), "sub", "trust.json")}
	c := New(cfg)
	_, err := c.Embed(context.Background(), []string{"x"})
	info := PendingCert(err)
	if info == nil {
		t.Fatalf("expected pending certificate, got %v", err)
	}
	if c.ApproveCert(info.Host, "00") == nil {
		t.Fatal("approved an unseen fingerprint")
	}
	if err := c.ApproveCert(info.Host, info.SHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Embed(context.Background(), []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if err := embedOnce(cfg); err != nil {
		t.Fatalf("approval not persisted: %v", err)
	}
	if got, err := New(cfg).CheckCerts(context.Background()); err != nil || len(got) != 0 {
		t.Fatalf("check: %v %v", got, err)
	}
	os.WriteFile(cfg.TrustFile, []byte(`{"`+info.Host+`":"`+strings.Repeat("ab", 32)+`"}`), 0o600)
	if got, err := New(cfg).CheckCerts(context.Background()); err != nil || len(got) != 1 {
		t.Fatalf("changed certificate should need approval: %v %v", got, err)
	}
}

func TestRateLimitWaitIsAtLeastOneMinute(t *testing.T) {
	c := New(config.Config{})
	for header, want := range map[string]time.Duration{"": time.Minute, "5": time.Minute, "90": 90 * time.Second, "600": 2 * time.Minute} {
		h := http.Header{}
		h.Set("Retry-After", header)
		if got := retryAfter(h, c.limit.window); got != want {
			t.Errorf("Retry-After %q: got %s, want %s", header, got, want)
		}
	}
	l := c.limit
	l.reserve("k", 1)
	l.quotas["k"].windowStart = time.Now().Add(-8 * time.Second)
	l.quotas["k"].exhausted = true
	if d := l.reserve("k", 1); d != time.Minute {
		t.Errorf("got %s, want a full minute", d)
	}
}
