package server

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"projectdoc/internal/config"
	"projectdoc/internal/neev"
	"projectdoc/internal/pipeline"
)

type Server struct {
	cfg     config.Config
	client  *neev.Client
	web     http.Handler
	sample  string
	mu      sync.Mutex
	jobs    map[string]*Job
	running bool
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
}

func New(cfg config.Config, client *neev.Client, web http.Handler, sample string) *Server {
	return &Server{cfg: cfg, client: client, web: web, sample: sample, jobs: map[string]*Job{}}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", s.web)
	mux.HandleFunc("/api/health", s.health)
	mux.HandleFunc("/api/jobs", s.jobsHandler)
	mux.HandleFunc("/api/jobs/", s.jobHandler)
	return mux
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
	localPath := strings.TrimSpace(r.FormValue("path"))
	work, err := os.MkdirTemp("", "projectdoc-src-*")
	if err != nil {
		http.Error(w, "cannot allocate workspace", http.StatusInternalServerError)
		return
	}

	projectPath := ""
	switch {
	case source == "sample":
		projectPath = s.sample
	case localPath != "":
		if !s.cfg.AllowLocalPaths {
			os.RemoveAll(work)
			http.Error(w, "local path analysis is disabled", http.StatusForbidden)
			return
		}
		clean, err := filepath.Abs(localPath)
		if err != nil {
			os.RemoveAll(work)
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
		st, err := os.Stat(clean)
		if err != nil || !st.IsDir() {
			os.RemoveAll(work)
			http.Error(w, "path is not a readable directory", http.StatusBadRequest)
			return
		}
		projectPath = clean
	default:
		file, hdr, err := r.FormFile("archive")
		if err != nil {
			os.RemoveAll(work)
			http.Error(w, "upload a zip archive, choose the sample project, or provide a local path", http.StatusBadRequest)
			return
		}
		defer file.Close()
		if hdr.Size > s.cfg.MaxUploadBytes {
			os.RemoveAll(work)
			http.Error(w, "archive exceeds upload limit", http.StatusBadRequest)
			return
		}
		zipPath := filepath.Join(work, "upload.zip")
		out, err := os.Create(zipPath)
		if err != nil {
			os.RemoveAll(work)
			http.Error(w, "cannot store upload", http.StatusInternalServerError)
			return
		}
		if _, err := io.Copy(out, io.LimitReader(file, s.cfg.MaxUploadBytes+1)); err != nil {
			out.Close()
			os.RemoveAll(work)
			http.Error(w, "cannot read upload", http.StatusBadRequest)
			return
		}
		out.Close()
		extractDir := filepath.Join(work, "project")
		if err := unzip(zipPath, extractDir, s.cfg.MaxFiles); err != nil {
			os.RemoveAll(work)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		projectPath = extractDir
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		if projectPath != s.sample && localPath == "" {
			os.RemoveAll(work)
		}
		http.Error(w, "an analysis job is already running", http.StatusTooManyRequests)
		return
	}
	id := newID()
	outDir := filepath.Join(s.cfg.OutputRoot, id)
	job := &Job{ID: id, Status: "running", Phase: "queued", OutputDir: outDir, CreatedAt: time.Now(), Logs: []string{"Job accepted"}}
	s.jobs[id] = job
	s.running = true
	s.mu.Unlock()

	go s.runJob(job, projectPath, work)
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) runJob(job *Job, projectPath, work string) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	_, err := pipeline.Run(ctx, s.client, pipeline.Options{
		ProjectPath:  projectPath,
		OutputDir:    job.OutputDir,
		MaxFiles:     s.cfg.MaxFiles,
		MaxFileBytes: s.cfg.MaxFileBytes,
		Log:          logf,
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		job.Status = "failed"
		job.Error = err.Error()
		job.Logs = append(job.Logs, "Failed: "+err.Error())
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
		http.ServeFile(w, r, filepath.Join(snapshot.OutputDir, filepath.FromSlash(rel)))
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

func unzip(src, dest string, maxFiles int) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return fmt.Errorf("invalid zip archive")
	}
	defer r.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	count := 0
	for _, f := range r.File {
		name := filepath.Clean(f.Name)
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("zip entry escapes destination")
		}
		target := filepath.Join(dest, name)
		rel, err := filepath.Rel(dest, target)
		if err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("zip entry escapes destination")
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
		_, copyErr := io.Copy(out, io.LimitReader(rc, 8<<20))
		out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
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
	if rel == "" || strings.Contains(rel, "..") || strings.HasPrefix(rel, "/") {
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
