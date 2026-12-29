package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"projectdoc/internal/config"
	"projectdoc/internal/neev"
)

func TestTrustApprovalIsLocalOnly(t *testing.T) {
	cases := []struct {
		listen, remote, host, site string
		want                       int
	}{
		{"127.0.0.1:1", "127.0.0.1:5", "127.0.0.1:1", "same-origin", http.StatusConflict},
		{"0.0.0.0:1", "127.0.0.1:5", "127.0.0.1:1", "same-origin", http.StatusForbidden},
		{"127.0.0.1:1", "10.0.0.2:5", "127.0.0.1:1", "same-origin", http.StatusForbidden},
		{"127.0.0.1:1", "127.0.0.1:5", "evil.example:1", "same-origin", http.StatusForbidden},
		{"127.0.0.1:1", "127.0.0.1:5", "127.0.0.1:1", "cross-site", http.StatusForbidden},
	}
	for _, tc := range cases {
		cfg := config.Config{ListenAddr: tc.listen, ChatBaseURL: "https://gw.internal", TrustFile: filepath.Join(t.TempDir(), "t.json")}
		srv := New(cfg, neev.New(cfg), http.NotFoundHandler(), "")
		req := httptest.NewRequest(http.MethodPost, "/api/trust-cert", strings.NewReader(`{"host":"gw.internal","sha256":"00"}`))
		req.RemoteAddr, req.Host = tc.remote, tc.host
		req.Header.Set("Sec-Fetch-Site", tc.site)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%+v: got %d", tc, rec.Code)
		}
	}
}
