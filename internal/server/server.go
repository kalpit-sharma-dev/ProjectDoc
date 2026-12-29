package server

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"projectdoc/internal/clone"
	"projectdoc/internal/config"
	"projectdoc/internal/logging"
	"projectdoc/internal/neev"
	"projectdoc/internal/pipeline"
)

const (
	maxJobsKept     = 8
	maxJobsPerHour  = 6
	minJobInterval  = 20 * time.Second
	maxExtractBytes = 80 << 20
	maxExtractFile  = 8 << 20
	jobTimeout      = 45 * time.Minute
)

type Server struct {
	cfg       config.Config
	client    *neev.Client
	web       http.Handler
	sample    string
	mu        sync.Mutex
	jobs      map[string]*Job
	order     []string
	running   bool
	starts    []time.Time
	lastStart time.Time
}

type Job struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Phase     string    `json:"phase"`
	Error     string    `json:"error,omitempty"`
	Logs      []string  `json:"logs"`
	Docs      []string  `json:"docs"`
	OutputDir string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`

	UntrustedCert *neev.CertInfo `json:"untrustedCert,omitempty"`
}

func New(cfg config.Config, client *neev.Client, web http.Handler, sample string) *Server {
	return &Server{cfg: cfg, client: client, web: web, sample: sample, jobs: map[string]*Job{}}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", s.web)
	mux.HandleFunc("/api/health", s.health)
	mux.HandleFunc("/api/jobs", s.jobsHandler)
	mux.HandleFunc("/api/trust-cert", s.trustHandler)
	mux.HandleFunc("/api/jobs/", s.jobHandler)
	return logRequests(mux)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	body   string
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status >= 400 && r.body == "" {
		r.body = strings.TrimSpace(string(b[:min(len(b), 300)]))
	}
	return r.ResponseWriter.Write(b)
}

// logRequests records API calls. Routine polling is logged at debug level.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		attrs := []any{"method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start).Round(time.Millisecond)}
		switch {
		case rec.status >= 400:
			slog.Warn("http request rejected", append(attrs, "reason", rec.body)...)
		case r.Method == http.MethodGet && !strings.HasSuffix(r.URL.Path, "/download"):
			slog.Debug("http request", attrs...)
		default:
			slog.Info("http request", attrs...)
		}
	})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	mode := "neev"
	if s.cfg.Mock {
		mode = "mock"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": mode})
}

func (s *Server) jobsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOriginWrite(r) {
		http.Error(w, "cross-site request refused", http.StatusForbidden)
		return
	}
	if err := r.ParseMultipartForm(s.cfg.MaxUploadBytes); err != nil {
		_ = r.ParseForm()
	}

	source := strings.TrimSpace(r.FormValue("source"))
	if strings.TrimSpace(r.FormValue("path")) != "" {
		http.Error(w, "the web app accepts the sample project, a zip upload, or a GitHub repository URL", http.StatusBadRequest)
		return
	}

	projectPath := ""
	githubRepo := ""
	displayRoot := ""
	var upload io.ReadCloser
	switch source {
	case "sample":
		projectPath = s.sample
	case "github":
		parsed, err := clone.ParseGitHub(r.FormValue("repo"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		githubRepo = parsed.Display
		displayRoot = "github.com/" + parsed.Display
	case "upload", "":
		file, hdr, err := r.FormFile("archive")
		if err != nil {
			http.Error(w, "upload a zip archive, choose the sample project, or enter a GitHub repository", http.StatusBadRequest)
			return
		}
		if hdr.Size > s.cfg.MaxUploadBytes {
			file.Close()
			http.Error(w, "archive exceeds upload limit", http.StatusBadRequest)
			return
		}
		upload = file
	default:
		http.Error(w, "upload a zip archive, choose the sample project, or enter a GitHub repository", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	if err := s.admitLocked(); err != nil {
		s.mu.Unlock()
		if upload != nil {
			upload.Close()
		}
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	s.mu.Unlock()

	work, err := os.MkdirTemp("", "projectdoc-src-*")
	if err != nil {
		if upload != nil {
			upload.Close()
		}
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		http.Error(w, "cannot allocate workspace", http.StatusInternalServerError)
		return
	}
	if githubRepo != "" {
		projectPath = filepath.Join(work, "project")
	}
	if upload != nil {
		defer upload.Close()
		zipPath := filepath.Join(work, "upload.zip")
		out, err := os.Create(zipPath)
		if err != nil {
			os.RemoveAll(work)
			s.releaseJobSlot()
			http.Error(w, "cannot store upload", http.StatusInternalServerError)
			return
		}
		written, err := io.Copy(out, io.LimitReader(upload, s.cfg.MaxUploadBytes+1))
		out.Close()
		if err != nil || written > s.cfg.MaxUploadBytes {
			os.RemoveAll(work)
			s.releaseJobSlot()
			http.Error(w, "archive exceeds upload limit", http.StatusBadRequest)
			return
		}
		extractDir := filepath.Join(work, "project")
		if err := unzip(zipPath, extractDir, s.cfg.MaxFiles, maxExtractBytes); err != nil {
			os.RemoveAll(work)
			s.releaseJobSlot()
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		projectPath = extractDir
	}

	s.mu.Lock()
	id := newID()
	outDir := filepath.Join(s.cfg.OutputRoot, id)
	job := &Job{ID: id, Status: "running", Phase: "queued", OutputDir: outDir, CreatedAt: time.Now(), Logs: []string{"Job accepted"}}
	s.jobs[id] = job
	s.order = append(s.order, id)
	s.pruneLocked()
	s.mu.Unlock()

	if source == "" {
		source = "upload"
	}
	slog.Info("job accepted", "job", id, "source", source, "repo", githubRepo, "output", outDir)
	snapshot := *job
	go s.runJob(job, projectPath, work, githubRepo, displayRoot)
	writeJSON(w, http.StatusAccepted, &snapshot)
}

func (s *Server) admitLocked() error {
	now := time.Now()
	if s.running {
		return fmt.Errorf("an analysis job is already running")
	}
	if !s.lastStart.IsZero() && now.Sub(s.lastStart) < minJobInterval {
		return fmt.Errorf("wait a few seconds before starting another analysis")
	}
	cutoff := now.Add(-time.Hour)
	kept := s.starts[:0]
	for _, t := range s.starts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	s.starts = kept
	if len(s.starts) >= maxJobsPerHour {
		return fmt.Errorf("analysis limit reached for this hour")
	}
	s.running = true
	s.lastStart = now
	s.starts = append(s.starts, now)
	return nil
}

func (s *Server) releaseJobSlot() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

func (s *Server) pruneLocked() {
	for len(s.order) > maxJobsKept {
		old := s.order[0]
		s.order = s.order[1:]
		if job := s.jobs[old]; job != nil {
			os.RemoveAll(job.OutputDir)
		}
		delete(s.jobs, old)
	}
}

func (s *Server) runJob(job *Job, projectPath, work, githubRepo, displayRoot string) {
	defer func() {
		os.RemoveAll(work)
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()
	logf := func(msg string) {
		s.mu.Lock()
		job.Logs = append(job.Logs, msg)
		job.Phase = msg
		s.mu.Unlock()
	}
	timeout := jobTimeout
	if s.cfg.JobTimeout > 0 {
		timeout = s.cfg.JobTimeout
	}
	ctx, cancel := context.WithTimeout(logging.With(context.Background(), "job", job.ID), timeout)
	defer cancel()
	logger := logging.From(ctx)
	elapsed := func() time.Duration { return time.Since(job.CreatedAt).Round(time.Millisecond) }
	if githubRepo != "" {
		logger.Info("cloning repository", "repo", githubRepo)
		logf("Cloning github.com/" + githubRepo)
		if _, err := clone.GitHub(ctx, githubRepo, projectPath, clone.Options{
			MaxFiles: s.cfg.MaxFiles,
			MaxBytes: maxExtractBytes,
		}); err != nil {
			logger.Error("clone failed", "repo", githubRepo, "duration", elapsed(), "error", err)
			s.mu.Lock()
			job.Status = "failed"
			job.Error = err.Error()
			job.Logs = append(job.Logs, "Failed: "+err.Error())
			s.mu.Unlock()
			return
		}
		logger.Info("clone complete", "repo", githubRepo, "duration", elapsed())
		logf("Clone complete")
	}
	_, err := pipeline.Run(ctx, s.client, pipeline.Options{
		ProjectPath:  projectPath,
		DisplayRoot:  displayRoot,
		OutputDir:    job.OutputDir,
		MaxFiles:     s.cfg.MaxFiles,
		MaxFileBytes: s.cfg.MaxFileBytes,
		Log:          logf,
	})
	if err != nil {
		logger.Error("job failed", "duration", elapsed(), "timeout", timeout, "error", err)
	} else {
		logger.Info("job completed", "duration", elapsed(), "output", job.OutputDir)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		job.Status = "failed"
		job.Error = logging.Redact(err.Error())
		job.Logs = append(job.Logs, "Failed: "+job.Error)
		job.UntrustedCert = s.pendingCert(err)
		return
	}
	job.Status = "completed"
	job.Phase = "Documentation completed"
	job.Docs = listDocs(job.OutputDir)
	job.Logs = append(job.Logs, "Documentation completed")
}

func (s *Server) jobHandler(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	job := s.jobs[parts[0]]
	var snapshot Job
	if job != nil {
		snapshot = *job
		snapshot.Logs = append([]string(nil), job.Logs...)
		snapshot.Docs = append([]string(nil), job.Docs...)
	}
	s.mu.Unlock()
	if job == nil {
		http.NotFound(w, r)
		return
	}
	if len(parts) == 1 {
		if snapshot.Status == "completed" && len(snapshot.Docs) == 0 {
			snapshot.Docs = listDocs(snapshot.OutputDir)
		}
		writeJSON(w, http.StatusOK, snapshot)
		return
	}
	if parts[1] == "download" {
		zipDir(w, snapshot.OutputDir, "documentation.zip")
		return
	}
	if parts[1] == "docs" && len(parts) >= 3 {
		rel := strings.Join(parts[2:], "/")
		if !safeDoc(rel) {
			http.Error(w, "invalid document path", http.StatusBadRequest)
			return
		}
		target := filepath.Join(snapshot.OutputDir, filepath.FromSlash(rel))
		cleanRoot, err := filepath.Abs(snapshot.OutputDir)
		if err != nil {
			http.Error(w, "invalid document path", http.StatusBadRequest)
			return
		}
		cleanTarget, err := filepath.Abs(target)
		if err != nil || !strings.HasPrefix(cleanTarget, cleanRoot+string(os.PathSeparator)) {
			http.Error(w, "invalid document path", http.StatusBadRequest)
			return
		}
		http.ServeFile(w, r, cleanTarget)
		return
	}
	http.NotFound(w, r)
}

func sameOriginWrite(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "" {
		return true
	}
	return site == "same-origin" || site == "none"
}

func unzip(src, dest string, maxFiles int, maxTotal int64) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return fmt.Errorf("invalid zip archive")
	}
	defer r.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	count := 0
	var total int64
	for _, f := range r.File {
		name := filepath.Clean(f.Name)
		if name == "." || strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("zip entry escapes destination")
		}
		target := filepath.Join(dest, name)
		rel, err := filepath.Rel(dest, target)
		if err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("zip entry escapes destination")
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive contains a symbolic link")
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		count++
		if count > maxFiles {
			return fmt.Errorf("archive contains too many files")
		}
		if f.UncompressedSize64 > uint64(maxExtractFile) {
			return fmt.Errorf("archive entry exceeds size limit")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, maxExtractFile+1))
		out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if n > maxExtractFile {
			return fmt.Errorf("archive entry exceeds size limit")
		}
		total += n
		if total > maxTotal {
			return fmt.Errorf("archive expands beyond the extraction limit")
		}
	}
	return nil
}

func zipDir(w http.ResponseWriter, dir, filename string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename="+filename)
	zw := zip.NewWriter(w)
	defer zw.Close()
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		fw, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(fw, f)
		return err
	})
}

func listDocs(dir string) []string {
	var out []string
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	return out
}

func safeDoc(rel string) bool {
	if rel == "" || strings.Contains(rel, "..") || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") {
		return false
	}
	return strings.HasSuffix(rel, ".md") || strings.HasSuffix(rel, ".mmd")
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
