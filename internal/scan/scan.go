package scan

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type File struct {
	RelPath  string
	AbsPath  string
	Ext      string
	Language string
	Bytes    int64
	Lines    int
	Content  string
	Skipped  bool
	SkipWhy  string
	IsBinary bool
}

type Result struct {
	Root      string
	Files     []File
	Dirs      []string
	Truncated bool
}

type Options struct {
	MaxFiles     int
	MaxFileBytes int64
}

func Walk(root string, opt Options) (Result, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return Result{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return Result{}, err
	}
	if !info.IsDir() {
		return Result{}, os.ErrInvalid
	}
	if opt.MaxFiles <= 0 {
		opt.MaxFiles = 8000
	}
	if opt.MaxFileBytes <= 0 {
		opt.MaxFileBytes = 512 * 1024
	}

	out := Result{Root: abs}
	err = filepath.WalkDir(abs, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			out.Files = append(out.Files, File{RelPath: rel, AbsPath: path, Skipped: true, SkipWhy: "symbolic link"})
			return nil
		}
		if d.IsDir() {
			if ignoreDir(d.Name()) {
				return filepath.SkipDir
			}
			out.Dirs = append(out.Dirs, rel)
			return nil
		}
		if ignoreFile(d.Name()) {
			return nil
		}
		if len(out.Files) >= opt.MaxFiles {
			out.Truncated = true
			return io.EOF
		}
		f, err := readFile(path, rel, opt.MaxFileBytes)
		if err != nil {
			out.Files = append(out.Files, File{RelPath: rel, AbsPath: path, Skipped: true, SkipWhy: err.Error()})
			return nil
		}
		out.Files = append(out.Files, f)
		return nil
	})
	if err == io.EOF {
		err = nil
	}
	return out, err
}

func readFile(abs, rel string, maxBytes int64) (File, error) {
	st, err := os.Lstat(abs)
	if err != nil {
		return File{}, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return File{RelPath: rel, AbsPath: abs, Skipped: true, SkipWhy: "symbolic link"}, nil
	}
	if !st.Mode().IsRegular() {
		return File{RelPath: rel, AbsPath: abs, Skipped: true, SkipWhy: "not a regular file"}, nil
	}
	f := File{
		RelPath:  rel,
		AbsPath:  abs,
		Ext:      strings.ToLower(filepath.Ext(rel)),
		Language: DetectLanguage(rel),
		Bytes:    st.Size(),
	}
	if st.Size() > maxBytes {
		f.Skipped = true
		f.SkipWhy = "file exceeds size limit"
		return f, nil
	}
	fhandle, err := os.Open(abs)
	if err != nil {
		return File{}, err
	}
	defer fhandle.Close()
	opened, err := fhandle.Stat()
	if err != nil {
		return File{}, err
	}
	if !opened.Mode().IsRegular() || opened.Mode()&os.ModeSymlink != 0 {
		return File{RelPath: rel, AbsPath: abs, Skipped: true, SkipWhy: "symbolic link"}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(fhandle, maxBytes+1))
	if err != nil {
		return File{}, err
	}
	if int64(len(raw)) > maxBytes {
		f.Skipped = true
		f.SkipWhy = "file exceeds size limit"
		return f, nil
	}
	if isBinary(raw) {
		f.IsBinary = true
		f.Skipped = true
		f.SkipWhy = "binary file"
		return f, nil
	}
	if !utf8.Valid(raw) {
		f.Skipped = true
		f.SkipWhy = "non-utf8 text"
		return f, nil
	}
	f.Content = string(raw)
	f.Lines = countLines(f.Content)
	if f.Language == "" {
		f.Language = sniffLanguage(rel, f.Content)
	}
	return f, nil
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := 1
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			n++
		}
	}
	if strings.HasSuffix(s, "\n") {
		n--
	}
	return n
}

func isBinary(raw []byte) bool {
	n := len(raw)
	if n > 8000 {
		n = 8000
	}
	for i := 0; i < n; i++ {
		if raw[i] == 0 {
			return true
		}
	}
	return false
}

func ignoreDir(name string) bool {
	switch name {
	case ".git", ".hg", ".svn", "node_modules", "vendor", "dist", "build", "target",
		"out", ".idea", ".vscode", "__pycache__", ".venv", "venv", ".next", "coverage",
		".gradle", ".mvn", "Pods", ".terraform":
		return true
	}
	return false
}

func ignoreFile(name string) bool {
	switch strings.ToLower(name) {
	case ".ds_store", "thumbs.db":
		return true
	}
	return false
}

func DetectLanguage(rel string) string {
	base := strings.ToLower(filepath.Base(rel))
	ext := strings.ToLower(filepath.Ext(rel))
	switch base {
	case "dockerfile", "containerfile":
		return "Docker"
	case "makefile", "gnumakefile":
		return "Make"
	case "go.mod", "go.sum":
		return "Go"
	case "package.json", "package-lock.json", "tsconfig.json":
		return "JavaScript"
	case "pom.xml", "build.gradle", "build.gradle.kts":
		return "Java"
	case "requirements.txt", "pyproject.toml", "setup.py", "pipfile":
		return "Python"
	case "cmakelists.txt":
		return "CMake"
	}
	switch ext {
	case ".go":
		return "Go"
	case ".py":
		return "Python"
	case ".java":
		return "Java"
	case ".kt", ".kts":
		return "Kotlin"
	case ".js", ".mjs", ".cjs":
		return "JavaScript"
	case ".jsx":
		return "React"
	case ".ts":
		return "TypeScript"
	case ".tsx":
		return "React"
	case ".html", ".htm":
		return "HTML"
	case ".css", ".scss", ".sass", ".less":
		return "CSS"
	case ".json":
		return "JSON"
	case ".yml", ".yaml":
		return "YAML"
	case ".xml":
		return "XML"
	case ".md", ".markdown":
		return "Markdown"
	case ".sql":
		return "SQL"
	case ".sh", ".bash":
		return "Shell"
	case ".rb":
		return "Ruby"
	case ".php":
		return "PHP"
	case ".cs":
		return "C#"
	case ".rs":
		return "Rust"
	case ".c", ".h":
		return "C"
	case ".cpp", ".cc", ".hpp":
		return "C++"
	case ".tf":
		return "Terraform"
	case ".proto":
		return "Protobuf"
	case ".graphql", ".gql":
		return "GraphQL"
	case ".vue":
		return "Vue"
	case ".svelte":
		return "Svelte"
	}
	return ""
}

func sniffLanguage(rel, content string) string {
	if strings.HasPrefix(content, "#!") {
		line, _, _ := strings.Cut(content, "\n")
		switch {
		case strings.Contains(line, "python"):
			return "Python"
		case strings.Contains(line, "node"):
			return "JavaScript"
		case strings.Contains(line, "bash") || strings.Contains(line, "sh"):
			return "Shell"
		}
	}
	if strings.Contains(content, "package main") && strings.Contains(content, "func ") {
		return "Go"
	}
	_ = rel
	return "Text"
}

func Head(s string, n int) string {
	sc := bufio.NewScanner(strings.NewReader(s))
	var b strings.Builder
	i := 0
	for sc.Scan() {
		if i >= n {
			break
		}
		b.WriteString(sc.Text())
		b.WriteByte('\n')
		i++
	}
	return b.String()
}
