package neev

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"projectdoc/internal/config"
)

// CertInfo describes a Neev server certificate awaiting approval.
type CertInfo struct {
	Host     string   `json:"host"`
	Names    []string `json:"names"`
	NotAfter string   `json:"notAfter"`
	SHA256   string   `json:"sha256"`
	SHA1     string   `json:"sha1"`
	Reason   string   `json:"reason"`
}

func certInfo(host, reason string, c *x509.Certificate) *CertInfo {
	s256, s1 := sha256.Sum256(c.Raw), sha1.Sum(c.Raw)
	names := append([]string{}, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		names = append(names, ip.String())
	}
	return &CertInfo{Host: host, Names: names, NotAfter: c.NotAfter.Format("2006-01-02"),
		SHA256: formatFingerprint(s256[:]), SHA1: formatFingerprint(s1[:]), Reason: reason}
}

// PendingCert returns the unapproved certificate behind err, if any.
func PendingCert(err error) *CertInfo {
	var ce *certError
	if errors.As(err, &ce) {
		return ce.pending
	}
	return nil
}

// trustStore remembers certificates the user approved for each Neev host.
// Hosts without an approval use normal system verification.
type trustStore struct {
	file    string
	hosts   map[string]string // host[:port] -> hostname
	mu      sync.Mutex
	saved   map[string]string
	pinned  map[string]http.RoundTripper
	pending map[string]*CertInfo
}

func newTrustStore(cfg config.Config) (*trustStore, error) {
	s := &trustStore{file: cfg.TrustFile, hosts: map[string]string{}, saved: map[string]string{},
		pinned: map[string]http.RoundTripper{}, pending: map[string]*CertInfo{}}
	for _, base := range []string{cfg.ChatBaseURL, cfg.EmbeddingBaseURL} {
		if u, err := url.Parse(base); err == nil && u.Scheme == "https" && u.Host != "" {
			s.hosts[strings.ToLower(u.Host)] = u.Hostname()
		}
	}
	b, err := os.ReadFile(s.file)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.saved); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.file, err)
	}
	if s.saved == nil {
		s.saved = map[string]string{}
	}
	for host := range s.hosts {
		if fp := s.saved[host]; fp != "" {
			if err := s.use(host, fp); err != nil {
				return nil, fmt.Errorf("%s: %w", s.file, err)
			}
			slog.Info("using saved trusted certificate", "host", host, "sha256", fp, "file", s.file)
		}
	}
	return s, nil
}

func (s *trustStore) use(host, fp string) error {
	pin, err := parseFingerprint(fp)
	if err != nil {
		return err
	}
	t := &trust{pins: [][]byte{pin}, pool: x509.NewCertPool()}
	hostname := s.hosts[host]
	tr := pinnedTransport(t, hostname)
	tr.TLSClientConfig.VerifyConnection = func(cs tls.ConnectionState) error {
		err := t.verify(hostname, cs.PeerCertificates)
		if err != nil && len(cs.PeerCertificates) > 0 && !t.pinned(cs.PeerCertificates[0]) {
			return s.offer(host, "the certificate has changed since you approved it", cs.PeerCertificates[0])
		}
		return err
	}
	s.pinned[host] = tr
	return nil
}

func (s *trustStore) offer(host, reason string, leaf *x509.Certificate) error {
	info := certInfo(host, reason, leaf)
	s.mu.Lock()
	s.pending[host] = info
	s.mu.Unlock()
	return &certError{pending: info, msg: fmt.Sprintf("the certificate for %s is not trusted (%s). If this is your internal Neev server, approve it with `go run ./cmd/projectdoc trust-cert` or set NEEV_TLS_FINGERPRINT=%s (SHA-1 %s)",
		host, reason, info.SHA256, info.SHA1)}
}

func (s *trustStore) RoundTrip(r *http.Request) (*http.Response, error) {
	host := strings.ToLower(r.URL.Host)
	if _, ok := s.hosts[host]; !ok || r.URL.Scheme != "https" {
		return http.DefaultTransport.RoundTrip(r)
	}
	s.mu.Lock()
	rt := s.pinned[host]
	s.mu.Unlock()
	if rt != nil {
		return rt.RoundTrip(r)
	}
	resp, err := http.DefaultTransport.RoundTrip(r)
	var ve *tls.CertificateVerificationError
	if errors.As(err, &ve) && len(ve.UnverifiedCertificates) > 0 {
		return nil, s.offer(host, ve.Err.Error(), ve.UnverifiedCertificates[0])
	}
	return resp, err
}

// ApproveCert saves the certificate this client last saw for host. The
// fingerprint must match, so only a certificate the server presented can
// be approved.
func (c *Client) ApproveCert(host, sha string) error {
	s := c.store
	if s == nil {
		return errors.New("certificate approval is not available")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	info := s.pending[host]
	if info == nil || info.SHA256 != sha {
		return errors.New("that certificate is no longer awaiting approval; start the analysis again")
	}
	s.saved[host] = info.SHA256
	b, _ := json.MarshalIndent(s.saved, "", "  ")
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(s.file, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := s.use(host, info.SHA256); err != nil {
		return err
	}
	delete(s.pending, host)
	slog.Info("trusted certificate saved", "host", host, "sha256", info.SHA256, "file", s.file)
	return nil
}

// CanApproveCerts reports whether approvals can be saved.
func (c *Client) CanApproveCerts() bool { return c != nil && c.store != nil }

// CheckCerts contacts each Neev host without credentials and returns the
// certificates that need approval.
func (c *Client) CheckCerts(ctx context.Context) ([]*CertInfo, error) {
	var out []*CertInfo
	seen := map[string]bool{}
	for _, base := range []string{c.cfg.ChatBaseURL, c.cfg.EmbeddingBaseURL} {
		u, err := url.Parse(base)
		if err != nil || u.Scheme != "https" || seen[u.Host] {
			continue
		}
		seen[u.Host] = true
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		req, err := http.NewRequestWithContext(cctx, http.MethodHead, base, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		resp, err := c.http.Do(req)
		cancel()
		if err != nil {
			if info := PendingCert(err); info != nil {
				out = append(out, info)
				continue
			}
			return nil, explainCertError(err)
		}
		resp.Body.Close()
	}
	return out, nil
}

func (s *trustStore) checkRedirect(req *http.Request, via []*http.Request) error {
	s.mu.Lock()
	pinned := s.pinned[strings.ToLower(via[0].URL.Host)] != nil
	s.mu.Unlock()
	if pinned {
		return http.ErrUseLastResponse
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}
