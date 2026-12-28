package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"projectdoc/internal/config"
)

func TestJobsRejectVisitorPath(t *testing.T) {
	srv := New(config.Config{MaxUploadBytes: 1 << 20, MaxFiles: 20, OutputRoot: t.TempDir()}, nil, http.NotFoundHandler(), t.TempDir())
	form := url.Values{}
	form.Set("source", "path")
	form.Set("path", "/etc")
	req := httptest.NewRequest(http.MethodPost, "/api/jobs", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.jobsHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected path rejection, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestJobsRejectNonGitHubClone(t *testing.T) {
	srv := New(config.Config{MaxUploadBytes: 1 << 20, MaxFiles: 20, OutputRoot: t.TempDir()}, nil, http.NotFoundHandler(), t.TempDir())
	form := url.Values{}
	form.Set("source", "github")
	form.Set("repo", "https://gitlab.com/octocat/Hello-World")
	req := httptest.NewRequest(http.MethodPost, "/api/jobs", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.jobsHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected github host rejection, got %d %s", rec.Code, rec.Body.String())
	}
}
