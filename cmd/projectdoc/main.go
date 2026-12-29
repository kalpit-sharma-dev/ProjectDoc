package main

import (
	"bufio"
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"projectdoc/internal/clone"
	"projectdoc/internal/config"
	"projectdoc/internal/logging"
	"projectdoc/internal/mockneev"
	"projectdoc/internal/neev"
	"projectdoc/internal/pipeline"
	"projectdoc/internal/server"
)

//go:embed all:web
var webFS embed.FS

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "usage: projectdoc <serve|analyze|trust-cert|mock-neev>\n")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		serve(os.Args[2:])
	case "analyze":
		analyze(os.Args[2:])
	case "trust-cert":
		trustCert(os.Args[2:])
	case "mock-neev":
		mock(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %s\n", os.Args[1])
		os.Exit(2)
	}
}

func serve(args []string) {
	fsFlags := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fsFlags.String("addr", "", "listen address")
	_ = fsFlags.Parse(args)
	cfg, closeLog := loadConfig()
	defer closeLog()
	if *addr != "" {
		cfg.ListenAddr = *addr
	}
	client, stop := clientFor(cfg)
	defer stop()

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	sample := samplePath()
	srv := server.New(cfg, client, http.FileServer(http.FS(sub)), sample)
	httpSrv := &http.Server{Addr: cfg.ListenAddr, Handler: srv.Handler()}
	go func() {
		mode := "Neev APIs"
		if cfg.Mock {
			mode = "local Neev mock"
		}
		slog.Info("ProjectDoc listening", "url", "http://"+cfg.ListenAddr, "mode", mode, "job_timeout", cfg.JobTimeout)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	wait()
	slog.Info("ProjectDoc shutting down")
	_ = httpSrv.Close()
}

func analyze(args []string) {
	fsFlags := flag.NewFlagSet("analyze", flag.ExitOnError)
	path := fsFlags.String("path", ".", "project directory")
	github := fsFlags.String("github", "", "GitHub repository URL or owner/name")
	out := fsFlags.String("out", "out/docs", "documentation output directory")
	_ = fsFlags.Parse(args)
	cfg, closeLog := loadConfig()
	defer closeLog()
	client, stop := clientFor(cfg)
	defer stop()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	projectPath := *path
	displayRoot := ""
	if *github != "" {
		tmp, err := os.MkdirTemp("", "projectdoc-clone-*")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(tmp)
		dest := filepath.Join(tmp, "project")
		repo, err := clone.GitHub(ctx, *github, dest, clone.Options{
			Token:    cfg.GitHubToken,
			MaxFiles: cfg.MaxFiles,
			MaxBytes: 80 << 20,
		})
		if err != nil {
			log.Fatal(err)
		}
		slog.Info("clone complete", "repo", repo.Display)
		projectPath = dest
		displayRoot = "github.com/" + repo.Display
	}
	res, err := pipeline.Run(ctx, client, pipeline.Options{
		ProjectPath:  projectPath,
		DisplayRoot:  displayRoot,
		OutputDir:    *out,
		MaxFiles:     cfg.MaxFiles,
		MaxFileBytes: cfg.MaxFileBytes,
	})
	if err != nil {
		slog.Error("analysis failed", "error", err)
		os.Exit(1)
	}
	slog.Info("wrote documentation", "output", res.OutputDir, "rounds", res.Rounds)
}

func loadConfig() (config.Config, func()) {
	applied, err := config.LoadDotEnv(".")
	if err != nil {
		log.Fatal("cannot read .env: ", err)
	}
	cfg := config.Load()
	closeLog := setupLogging(cfg)
	if len(applied) > 0 {
		slog.Info("loaded settings from .env", "names", strings.Join(applied, ","))
	}
	return cfg, closeLog
}

// trustCert shows each untrusted Neev certificate and saves the ones the
// user approves.
func trustCert(args []string) {
	fsFlags := flag.NewFlagSet("trust-cert", flag.ExitOnError)
	yes := fsFlags.Bool("yes", false, "approve without asking")
	_ = fsFlags.Parse(args)
	cfg, closeLog := loadConfig()
	defer closeLog()
	if cfg.Mock {
		log.Fatal("set NEEV_CHAT_BASE_URL first")
	}
	client, stop := clientFor(cfg)
	defer stop()
	pending, err := client.CheckCerts(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	if len(pending) == 0 {
		fmt.Println("The Neev certificates are already trusted.")
		return
	}
	in := bufio.NewReader(os.Stdin)
	for _, info := range pending {
		fmt.Printf("\nHost:        %s\nNames:       %s\nValid until: %s\nProblem:     %s\nSHA-1:       %s\nSHA-256:     %s\n\n",
			info.Host, strings.Join(info.Names, ", "), info.NotAfter, info.Reason, info.SHA1, info.SHA256)
		if !*yes {
			fmt.Print("Trust this certificate? [y/N] ")
			answer, _ := in.ReadString('\n')
			if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
				fmt.Println("Not trusted.")
				continue
			}
		}
		if err := client.ApproveCert(info.Host, info.SHA256); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Saved. Restart ProjectDoc if it is running.")
	}
}

func setupLogging(cfg config.Config) func() {
	logging.AddSecrets(cfg.ChatAPIKey, cfg.EmbeddingAPIKey, cfg.GitHubToken)
	closeLog, err := logging.Setup(cfg.LogLevel, cfg.LogFile)
	if err != nil {
		log.Fatal(err)
	}
	return closeLog
}

func mock(args []string) {
	fsFlags := flag.NewFlagSet("mock-neev", flag.ExitOnError)
	addr := fsFlags.String("addr", "127.0.0.1:43148", "listen address")
	_ = fsFlags.Parse(args)
	log.Printf("mock Neev listening on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, mockneev.Handler()))
}

func clientFor(cfg config.Config) (*neev.Client, func()) {
	if !cfg.Mock {
		if err := neev.ValidateTLS(cfg); err != nil {
			slog.Error("invalid TLS settings", "error", err)
			os.Exit(1)
		}
		trust := "system"
		switch {
		case cfg.TLSFingerprint != "" && cfg.TLSCAFile != "":
			trust = "fingerprint+ca-file"
		case cfg.TLSFingerprint != "":
			trust = "fingerprint"
		case cfg.TLSCAFile != "":
			trust = "ca-file"
		}
		slog.Info("neev configuration",
			"chat_url", logging.SafeURL(neev.ChatEndpoint(cfg)), "chat_model", cfg.ChatModel, "chat_key_set", cfg.ChatAPIKey != "",
			"embedding_url", logging.SafeURL(neev.EmbeddingEndpoint(cfg)), "embedding_model", cfg.EmbeddingModel, "embedding_key_set", cfg.EmbeddingAPIKey != "",
			"tls_trust", trust, "http_timeout", cfg.HTTPTimeout, "requests_per_minute", cfg.RequestsPerMinute,
			"max_prompt_tokens", cfg.MaxPromptTokens, "max_completion_tokens", cfg.MaxCompletionToks, "min_prompt_tokens", cfg.MinPromptTokens)
		return neev.New(cfg), func() {}
	}
	cfg.TLSFingerprint, cfg.TLSCAFile, cfg.TrustFile, cfg.RequestsPerMinute = "", "", "", 0
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Handler: mockneev.Handler()}
	go func() { _ = srv.Serve(ln) }()
	cfg.ChatBaseURL = "http://" + ln.Addr().String() + "/v1"
	cfg.EmbeddingBaseURL = cfg.ChatBaseURL
	cfg.ChatURLExact, cfg.EmbeddingURLExact = false, false
	cfg.ChatAPIKey = "mock"
	cfg.EmbeddingAPIKey = "mock"
	return neev.New(cfg), func() { _ = srv.Close() }
}

func samplePath() string {
	candidates := []string{
		"examples/polyglot-ledger",
		filepath.Join("..", "..", "examples", "polyglot-ledger"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			abs, _ := filepath.Abs(c)
			return abs
		}
	}
	return "examples/polyglot-ledger"
}

func wait() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
}
