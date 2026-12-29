package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"projectdoc/internal/clone"
	"projectdoc/internal/config"
	"projectdoc/internal/mockneev"
	"projectdoc/internal/neev"
	"projectdoc/internal/pipeline"
	"projectdoc/internal/server"
)

//go:embed all:web
var webFS embed.FS

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "usage: projectdoc <serve|analyze|mock-neev>\n")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		serve(os.Args[2:])
	case "analyze":
		analyze(os.Args[2:])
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
	cfg := config.Load()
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
		log.Printf("ProjectDoc listening on http://%s (%s)", cfg.ListenAddr, mode)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	wait()
	_ = httpSrv.Close()
}

func analyze(args []string) {
	fsFlags := flag.NewFlagSet("analyze", flag.ExitOnError)
	path := fsFlags.String("path", ".", "project directory")
	github := fsFlags.String("github", "", "GitHub repository URL or owner/name")
	out := fsFlags.String("out", "out/docs", "documentation output directory")
	_ = fsFlags.Parse(args)
	cfg := config.Load()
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
		log.Printf("cloned github.com/%s", repo.Display)
		projectPath = dest
		displayRoot = "github.com/" + repo.Display
	}
	res, err := pipeline.Run(ctx, client, pipeline.Options{
		ProjectPath:  projectPath,
		DisplayRoot:  displayRoot,
		OutputDir:    *out,
		MaxFiles:     cfg.MaxFiles,
		MaxFileBytes: cfg.MaxFileBytes,
		Log:          func(msg string) { log.Print(msg) },
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote documentation to %s in %d round(s)", res.OutputDir, res.Rounds)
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
			log.Fatal(err)
		}
		return neev.New(cfg), func() {}
	}
	cfg.TLSFingerprint, cfg.TLSCAFile, cfg.RequestsPerMinute = "", "", 0
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Handler: mockneev.Handler()}
	go func() { _ = srv.Serve(ln) }()
	cfg.ChatBaseURL = "http://" + ln.Addr().String() + "/v1"
	cfg.EmbeddingBaseURL = cfg.ChatBaseURL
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
