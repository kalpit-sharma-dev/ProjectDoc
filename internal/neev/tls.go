package neev

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"projectdoc/internal/config"
)

// certError marks a certificate failure. Retrying cannot fix it.
type certError struct {
	msg     string
	pending *CertInfo
}

func (e *certError) Error() string { return e.msg }

func isCertError(err error) bool {
	var ce *certError
	return errors.As(err, &ce)
}

// trust holds the certificates the operator chose to trust for Neev.
type trust struct {
	pins  [][]byte
	certs []*x509.Certificate
	pool  *x509.CertPool
}

// ValidateTLS reports whether the configured Neev TLS settings are usable.
func ValidateTLS(cfg config.Config) error {
	_, err := loadTrust(cfg)
	return err
}

func loadTrust(cfg config.Config) (*trust, error) {
	if cfg.TLSFingerprint == "" && cfg.TLSCAFile == "" {
		return nil, nil
	}
	t := &trust{pool: x509.NewCertPool()}
	for _, raw := range strings.Split(cfg.TLSFingerprint, ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		pin, err := parseFingerprint(raw)
		if err != nil {
			return nil, err
		}
		t.pins = append(t.pins, pin)
	}
	if cfg.TLSCAFile != "" {
		data, err := os.ReadFile(cfg.TLSCAFile)
		if err != nil {
			return nil, fmt.Errorf("read NEEV_TLS_CA_FILE: %w", err)
		}
		certs, err := parseCerts(data)
		if err != nil {
			return nil, fmt.Errorf("parse NEEV_TLS_CA_FILE: %w", err)
		}
		t.certs = certs
		for _, c := range certs {
			t.pool.AddCert(c)
		}
	}
	if len(t.pins) == 0 && len(t.certs) == 0 {
		return nil, errors.New("NEEV_TLS_FINGERPRINT contains no fingerprint")
	}
	return t, nil
}

func parseFingerprint(raw string) ([]byte, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, prefix := range []string{"sha256 fingerprint=", "sha1 fingerprint=", "sha256:", "sha1:"} {
		s = strings.TrimPrefix(s, prefix)
	}
	s = strings.NewReplacer(":", "", " ", "").Replace(s)
	b, err := hex.DecodeString(s)
	if err != nil || (len(b) != sha256.Size && len(b) != sha1.Size) {
		return nil, errors.New("NEEV_TLS_FINGERPRINT must be a SHA-256 or SHA-1 certificate fingerprint in hex")
	}
	return b, nil
}

func parseCerts(data []byte) ([]*x509.Certificate, error) {
	if !bytes.Contains(data, []byte("-----BEGIN")) {
		return x509.ParseCertificates(data)
	}
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, c)
	}
	if len(certs) == 0 {
		return nil, errors.New("no certificate found")
	}
	return certs, nil
}

func formatFingerprint(sum []byte) string {
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = strings.ToUpper(hex.EncodeToString([]byte{b}))
	}
	return strings.Join(parts, ":")
}

func describeCert(c *x509.Certificate) string {
	s256 := sha256.Sum256(c.Raw)
	s1 := sha1.Sum(c.Raw)
	return fmt.Sprintf("SHA-256 %s (SHA-1 %s)", formatFingerprint(s256[:]), formatFingerprint(s1[:]))
}

func (t *trust) pinned(leaf *x509.Certificate) bool {
	for _, c := range t.certs {
		if bytes.Equal(c.Raw, leaf.Raw) {
			return true
		}
	}
	s256 := sha256.Sum256(leaf.Raw)
	s1 := sha1.Sum(leaf.Raw)
	for _, pin := range t.pins {
		sum := s256[:]
		if len(pin) == sha1.Size {
			sum = s1[:]
		}
		if subtle.ConstantTimeCompare(pin, sum) == 1 {
			return true
		}
	}
	return false
}

// verify accepts a server whose certificate is exactly one the operator
// pinned, or one issued by a CA in NEEV_TLS_CA_FILE for this host.
func (t *trust) verify(host string, chain []*x509.Certificate) error {
	if len(chain) == 0 {
		return &certError{msg: "server presented no certificate"}
	}
	leaf := chain[0]
	if t.pinned(leaf) {
		now := time.Now()
		if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
			return &certError{msg: fmt.Sprintf("the trusted certificate for %s is outside its validity period (%s to %s)",
				host, leaf.NotBefore.Format("2006-01-02"), leaf.NotAfter.Format("2006-01-02"))}
		}
		return nil
	}
	if len(t.certs) == 0 {
		return &certError{msg: fmt.Sprintf("certificate for %s does not match NEEV_TLS_FINGERPRINT; server presented %s", host, describeCert(leaf))}
	}
	inter := x509.NewCertPool()
	for _, c := range chain[1:] {
		inter.AddCert(c)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: t.pool, Intermediates: inter, DNSName: host}); err != nil {
		return &certError{msg: fmt.Sprintf("certificate for %s is not trusted by NEEV_TLS_CA_FILE: %v", host, err)}
	}
	return nil
}

// hostTransport sends each configured Neev host through its own verifier.
type hostTransport map[string]http.RoundTripper

func (h hostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rt, ok := h[strings.ToLower(r.URL.Host)]
	if !ok {
		return nil, &certError{msg: "refusing to send a Neev request to unconfigured host " + r.URL.Host}
	}
	return rt.RoundTrip(r)
}

type failTransport struct{ err error }

func (f failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &certError{msg: f.err.Error()}
}

func pinnedTransport(t *trust, host string) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		// The platform verifier rejects some internal certificates, such as
		// long-lived ones on macOS. VerifyConnection replaces it and runs on
		// every handshake, including resumed sessions.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			return t.verify(host, cs.PeerCertificates)
		},
	}
	return tr
}

func newHTTPClient(cfg config.Config) *http.Client {
	client := &http.Client{Timeout: cfg.HTTPTimeout}
	t, err := loadTrust(cfg)
	if err != nil {
		client.Transport = failTransport{err}
		return client
	}
	if t == nil {
		return client
	}
	hosts := hostTransport{}
	for _, base := range []string{cfg.ChatBaseURL, cfg.EmbeddingBaseURL} {
		u, err := url.Parse(base)
		if err != nil || u.Host == "" {
			continue
		}
		hosts[strings.ToLower(u.Host)] = pinnedTransport(t, u.Hostname())
	}
	client.Transport = hosts
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

// explainCertError adds guidance to a default verification failure.
func explainCertError(err error) error {
	var ve *tls.CertificateVerificationError
	if !errors.As(err, &ve) {
		return err
	}
	msg := err.Error()
	if len(ve.UnverifiedCertificates) > 0 {
		leaf := ve.UnverifiedCertificates[0]
		s256 := sha256.Sum256(leaf.Raw)
		s1 := sha1.Sum(leaf.Raw)
		msg += fmt.Sprintf(". If this is your internal Neev server, confirm its SHA-1 fingerprint %s matches the one you expect, then set NEEV_TLS_FINGERPRINT=%s and restart ProjectDoc",
			formatFingerprint(s1[:]), formatFingerprint(s256[:]))
	}
	return &certError{msg: msg}
}
