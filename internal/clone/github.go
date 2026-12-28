package clone

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	ownerRepo = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	segment   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

type Repo struct {
	Owner    string
	Name     string
	CloneURL string
	Display  string
}

func ParseGitHub(raw string) (Repo, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Repo{}, fmt.Errorf("enter a GitHub repository URL")
	}
	if ownerRepo.MatchString(raw) {
		parts := strings.Split(raw, "/")
		return repoFrom(parts[0], parts[1])
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Repo{}, fmt.Errorf("invalid GitHub URL")
	}
	if u.Scheme != "https" {
		return Repo{}, fmt.Errorf("GitHub clones use https URLs")
	}
	if u.User != nil {
		return Repo{}, fmt.Errorf("do not put credentials in the GitHub URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "github.com" && host != "www.github.com" {
		return Repo{}, fmt.Errorf("only github.com repositories can be cloned")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return Repo{}, fmt.Errorf("GitHub URL must include owner and repository")
	}
	return repoFrom(parts[0], strings.TrimSuffix(parts[1], ".git"))
}

func repoFrom(owner, name string) (Repo, error) {
	name = strings.TrimSuffix(name, ".git")
	if !segment.MatchString(owner) || !segment.MatchString(name) {
		return Repo{}, fmt.Errorf("invalid GitHub owner or repository name")
	}
	if owner == "." || owner == ".." || name == "." || name == ".." {
		return Repo{}, fmt.Errorf("invalid GitHub owner or repository name")
	}
	return Repo{
		Owner:    owner,
		Name:     name,
		CloneURL: "https://github.com/" + owner + "/" + name + ".git",
		Display:  owner + "/" + name,
	}, nil
}

type Options struct {
	Token    string
	Timeout  time.Duration
	MaxBytes int64
	MaxFiles int
}

func GitHub(ctx context.Context, raw, dest string, opt Options) (Repo, error) {
	repo, err := ParseGitHub(raw)
	if err != nil {
		return Repo{}, err
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 2 * time.Minute
	}
	if opt.MaxBytes <= 0 {
		opt.MaxBytes = 80 << 20
	}
	if opt.MaxFiles <= 0 {
		opt.MaxFiles = 8000
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return Repo{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()

	args := []string{"clone", "--depth", "1", "--single-branch", "--", repo.CloneURL, dest}
	if opt.Token != "" {
		args = append([]string{"-c", "http.extraHeader=AUTHORIZATION: bearer " + opt.Token}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=echo",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if opt.Token != "" {
			msg = strings.ReplaceAll(msg, opt.Token, "[redacted]")
		}
		if msg == "" {
			msg = err.Error()
		}
		return Repo{}, fmt.Errorf("clone %s failed: %s", repo.Display, msg)
	}
	if err := checkTree(dest, opt.MaxFiles, opt.MaxBytes); err != nil {
		_ = os.RemoveAll(dest)
		return Repo{}, err
	}
	return repo, nil
}

func checkTree(root string, maxFiles int, maxBytes int64) error {
	files := 0
	var total int64
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		total += info.Size()
		if files > maxFiles {
			return fmt.Errorf("cloned repository has too many files")
		}
		if total > maxBytes {
			return fmt.Errorf("cloned repository exceeds the size limit")
		}
		return nil
	})
}
