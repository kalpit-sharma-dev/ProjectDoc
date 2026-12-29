package server

import (
	"encoding/json"
	"net"
	"net/http"

	"projectdoc/internal/neev"
)

func isLoopback(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// localApproval reports whether certificates may be approved from the web
// UI. Only a server bound to this machine offers it.
func (s *Server) localApproval() bool {
	return s.client.CanApproveCerts() && isLoopback(s.cfg.ListenAddr)
}

func (s *Server) pendingCert(err error) *neev.CertInfo {
	if !s.localApproval() {
		return nil
	}
	return neev.PendingCert(err)
}

func (s *Server) trustHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// The Host check stops another site reaching this server through DNS rebinding.
	if !s.localApproval() || !isLoopback(r.RemoteAddr) || !isLoopback(r.Host) || r.Header.Get("Sec-Fetch-Site") != "same-origin" {
		http.Error(w, "certificates can only be approved from ProjectDoc on this machine", http.StatusForbidden)
		return
	}
	var body struct {
		Host   string `json:"host"`
		SHA256 string `json:"sha256"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if err := s.client.ApproveCert(body.Host, body.SHA256); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.mu.Lock()
	s.lastStart = s.lastStart.Add(-minJobInterval)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
