package analyze

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"projectdoc/internal/scan"
)

type Inventory struct {
	Root           string        `json:"root"`
	FileCount      int           `json:"fileCount"`
	DirCount       int           `json:"dirCount"`
	Languages      []LangStat    `json:"languages"`
	Files          []FileSummary `json:"files"`
	EntryPoints    []Finding     `json:"entryPoints"`
	Manifests      []Manifest    `json:"manifests"`
	Dependencies   []Dependency  `json:"dependencies"`
	EnvNames       []Finding     `json:"envNames"`
	APIs           []API         `json:"apis"`
	Databases      []Finding     `json:"databases"`
	ExternalCalls  []Finding     `json:"externalCalls"`
	Messaging      []Finding     `json:"messaging"`
	Caching        []Finding     `json:"caching"`
	Logging        []Finding     `json:"logging"`
	BuildFiles     []string      `json:"buildFiles"`
	DockerFiles    []string      `json:"dockerFiles"`
	K8sFiles       []string      `json:"k8sFiles"`
	CIFiles        []string      `json:"ciFiles"`
	TestFiles      []string      `json:"testFiles"`
	ConfigFiles    []string      `json:"configFiles"`
	Symbols        []Symbol      `json:"symbols"`
	Imports        []ImportEdge  `json:"imports"`
	ModuleGraph    []ModuleDep   `json:"moduleGraph"`
	MissingSignals []string      `json:"missingSignals"`
	Skipped        []string      `json:"skipped"`
}

type LangStat struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
	Lines    int    `json:"lines"`
}

type FileSummary struct {
	Path     string `json:"path"`
	Language string `json:"language"`
	Lines    int    `json:"lines"`
	Bytes    int64  `json:"bytes"`
}

type Finding struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

type Manifest struct {
	Path         string   `json:"path"`
	Ecosystem    string   `json:"ecosystem"`
	Name         string   `json:"name,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
}

type Dependency struct {
	Name      string `json:"name"`
	Ecosystem string `json:"ecosystem"`
	Source    string `json:"source"`
}

type API struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol,omitempty"`
}

type Symbol struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Language string `json:"language"`
}

type ImportEdge struct {
	From   string `json:"from"`
	Import string `json:"import"`
	Line   int    `json:"line"`
}

type ModuleDep struct {
	Module    string   `json:"module"`
	DependsOn []string `json:"dependsOn"`
}

func Build(root string, walked scan.Result) Inventory {
	inv := Inventory{
		Root:      root,
		FileCount: len(walked.Files),
		DirCount:  len(walked.Dirs),
	}
	lang := map[string]*LangStat{}
	modules := map[string]map[string]struct{}{}

	for _, f := range walked.Files {
		if f.Skipped {
			inv.Skipped = append(inv.Skipped, fmt.Sprintf("%s (%s)", f.RelPath, f.SkipWhy))
			continue
		}
		inv.Files = append(inv.Files, FileSummary{Path: f.RelPath, Language: f.Language, Lines: f.Lines, Bytes: f.Bytes})
		st := lang[f.Language]
		if st == nil {
			st = &LangStat{Language: f.Language}
			lang[f.Language] = st
		}
		st.Files++
		st.Lines += f.Lines

		classifyFile(&inv, f)
		extractFromFile(&inv, f, modules)
	}

	for _, st := range lang {
		inv.Languages = append(inv.Languages, *st)
	}
	sort.Slice(inv.Languages, func(i, j int) bool { return inv.Languages[i].Lines > inv.Languages[j].Lines })
	sort.Slice(inv.Files, func(i, j int) bool { return inv.Files[i].Path < inv.Files[j].Path })

	for mod, deps := range modules {
		var list []string
		for d := range deps {
			if d != mod {
				list = append(list, d)
			}
		}
		sort.Strings(list)
		inv.ModuleGraph = append(inv.ModuleGraph, ModuleDep{Module: mod, DependsOn: list})
	}
	sort.Slice(inv.ModuleGraph, func(i, j int) bool { return inv.ModuleGraph[i].Module < inv.ModuleGraph[j].Module })

	if len(inv.Databases) == 0 {
		inv.MissingSignals = append(inv.MissingSignals, "No database driver, ORM, migration, or SQL usage was verified in source.")
	}
	if len(inv.APIs) == 0 {
		inv.MissingSignals = append(inv.MissingSignals, "No HTTP route declarations were matched by the static detectors.")
	}
	if len(inv.DockerFiles) == 0 && len(inv.K8sFiles) == 0 {
		inv.MissingSignals = append(inv.MissingSignals, "No Docker or Kubernetes manifests were found.")
	}
	if len(inv.CIFiles) == 0 {
		inv.MissingSignals = append(inv.MissingSignals, "No CI pipeline files were found.")
	}
	if len(inv.TestFiles) == 0 {
		inv.MissingSignals = append(inv.MissingSignals, "No test files were identified by naming conventions.")
	}
	return inv
}

func (inv Inventory) CompactJSON() string {
	type compact struct {
		Languages      []LangStat    `json:"languages"`
		EntryPoints    []Finding     `json:"entryPoints"`
		Manifests      []Manifest    `json:"manifests"`
		Dependencies   []Dependency  `json:"dependencies"`
		EnvNames       []Finding     `json:"envNames"`
		APIs           []API         `json:"apis"`
		Databases      []Finding     `json:"databases"`
		ExternalCalls  []Finding     `json:"externalCalls"`
		Messaging      []Finding     `json:"messaging"`
		Caching        []Finding     `json:"caching"`
		BuildFiles     []string      `json:"buildFiles"`
		DockerFiles    []string      `json:"dockerFiles"`
		CIFiles        []string      `json:"ciFiles"`
		TestFiles      []string      `json:"testFiles"`
		ModuleGraph    []ModuleDep   `json:"moduleGraph"`
		MissingSignals []string      `json:"missingSignals"`
		FileCount      int           `json:"fileCount"`
		TopFiles       []FileSummary `json:"topFiles"`
		Symbols        []Symbol      `json:"symbols"`
	}
	top := inv.Files
	if len(top) > 80 {
		top = top[:80]
	}
	syms := inv.Symbols
	if len(syms) > 120 {
		syms = syms[:120]
	}
	c := compact{
		Languages: inv.Languages, EntryPoints: inv.EntryPoints, Manifests: inv.Manifests,
		Dependencies: inv.Dependencies, EnvNames: inv.EnvNames, APIs: inv.APIs,
		Databases: inv.Databases, ExternalCalls: inv.ExternalCalls, Messaging: inv.Messaging,
		Caching: inv.Caching, BuildFiles: inv.BuildFiles, DockerFiles: inv.DockerFiles,
		CIFiles: inv.CIFiles, TestFiles: inv.TestFiles, ModuleGraph: inv.ModuleGraph,
		MissingSignals: inv.MissingSignals, FileCount: inv.FileCount, TopFiles: top, Symbols: syms,
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return string(b)
}

func classifyFile(inv *Inventory, f scan.File) {
	p := f.RelPath
	base := path.Base(p)
	lower := strings.ToLower(p)
	switch {
	case strings.Contains(lower, "dockerfile") || base == "docker-compose.yml" || base == "docker-compose.yaml" || base == "compose.yml":
		inv.DockerFiles = append(inv.DockerFiles, p)
	}
	if strings.Contains(lower, "k8s/") || strings.Contains(lower, "kubernetes/") || strings.Contains(lower, "helm/") || strings.HasSuffix(lower, "chart.yaml") {
		inv.K8sFiles = append(inv.K8sFiles, p)
	}
	if strings.Contains(lower, ".github/workflows/") || base == ".gitlab-ci.yml" || base == "jenkinsfile" || strings.Contains(lower, "azure-pipelines") {
		inv.CIFiles = append(inv.CIFiles, p)
	}
	if isTest(p) {
		inv.TestFiles = append(inv.TestFiles, p)
	}
	if isBuild(base) {
		inv.BuildFiles = append(inv.BuildFiles, p)
	}
	if isConfig(base, f.Language) {
		inv.ConfigFiles = append(inv.ConfigFiles, p)
	}
}

func isTest(p string) bool {
	l := strings.ToLower(p)
	return strings.Contains(l, "_test.") || strings.Contains(l, ".test.") || strings.Contains(l, ".spec.") ||
		strings.Contains(l, "/test/") || strings.Contains(l, "/tests/") || strings.HasPrefix(l, "test_")
}

func isBuild(base string) bool {
	switch strings.ToLower(base) {
	case "makefile", "go.mod", "package.json", "pom.xml", "build.gradle", "build.gradle.kts",
		"pyproject.toml", "requirements.txt", "cargo.toml", "cmakelists.txt", "build.sbt":
		return true
	}
	return false
}

func isConfig(base, lang string) bool {
	l := strings.ToLower(base)
	if strings.HasPrefix(l, ".env") || strings.Contains(l, "config") || strings.HasSuffix(l, ".properties") {
		return true
	}
	return lang == "YAML" || lang == "JSON" || lang == "XML"
}

var (
	reGoMain     = regexp.MustCompile(`(?m)^func\s+main\s*\(`)
	rePyMain     = regexp.MustCompile(`(?m)if\s+__name__\s*==\s*['"]__main__['"]`)
	reJavaMain   = regexp.MustCompile(`public\s+static\s+void\s+main\s*\(`)
	reJSEntry    = regexp.MustCompile(`(?m)(createRoot\(|ReactDOM\.render\(|app\.listen\(|createServer\()`)
	reEnv        = regexp.MustCompile(`(?:os\.Getenv|os\.LookupEnv|os\.environ(?:\.get)?|process\.env\.|System\.getenv|os\.Getenv\()\(?["']?([A-Z][A-Z0-9_]{2,})["']?`)
	reEnv2       = regexp.MustCompile(`(?:Getenv|LookupEnv|environ\.get|getenv)\(\s*["']([A-Z][A-Z0-9_]{2,})["']`)
	reEnvJS      = regexp.MustCompile(`process\.env\.([A-Z][A-Z0-9_]{2,})`)
	reSQL        = regexp.MustCompile(`(?i)\b(select|insert|update|delete|create table|alter table)\b`)
	reDB         = regexp.MustCompile(`(?i)(database/sql|gorm\.|sqlx\.|mongo(db)?|mongoose|psycopg|sqlalchemy|jdbc:|hibernate|pgx|redis|dynamodb|cassandra)`)
	reHTTPClient = regexp.MustCompile(`(?i)(http\.(Get|Post|NewRequest)|fetch\(|axios\.|requests\.(get|post)|RestTemplate|WebClient|HttpClient)`)
	reMsg        = regexp.MustCompile(`(?i)(kafka|rabbitmq|amqp|nats|sqs|pubsub|pulsar)`)
	reCache      = regexp.MustCompile(`(?i)(redis|memcached|caffeine|groupcache|lru\.New)`)
	reLog        = regexp.MustCompile(`(?i)(log\.(Print|Info|Error)|logger\.|zap\.|logrus|winston|slf4j|logging\.)`)
	reGoFunc     = regexp.MustCompile(`(?m)^func\s+(\([^)]+\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	reGoType     = regexp.MustCompile(`(?m)^type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(struct|interface)`)
	rePyDef      = regexp.MustCompile(`(?m)^(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	rePyClass    = regexp.MustCompile(`(?m)^class\s+([A-Za-z_][A-Za-z0-9_]*)`)
	reJavaType   = regexp.MustCompile(`(?m)(class|interface|enum)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	reJSFunc     = regexp.MustCompile(`(?m)(?:function\s+([A-Za-z_][A-Za-z0-9_]*)|(?:const|let|var)\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:async\s*)?\()`)
	reImportGo   = regexp.MustCompile(`(?m)^\s*"([^"]+)"`)
	reImportPy   = regexp.MustCompile(`(?m)^(?:from\s+([\w\.]+)\s+import|import\s+([\w\.]+))`)
	reImportJS   = regexp.MustCompile(`(?m)(?:import\s+.*?from\s+['"]([^'"]+)['"]|require\(\s*['"]([^'"]+)['"]\s*\))`)
	reImportJava = regexp.MustCompile(`(?m)^import\s+([\w\.]+)\s*;`)
	reRoute      = regexp.MustCompile(`(?i)(?:HandleFunc|Handle|GET|POST|PUT|PATCH|DELETE|Get|Post|Put|Patch|Delete|get|post|put|patch|delete|route)\(\s*["']([^"']+)["']`)
	reSpring     = regexp.MustCompile(`@(Get|Post|Put|Patch|Delete|Request)Mapping\(\s*(?:value\s*=\s*)?["']([^"']+)["']`)
	reFlask      = regexp.MustCompile(`@(?:app|bp|router)\.(get|post|put|patch|delete|route)\(\s*["']([^"']+)["']`)
	reReactRoute = regexp.MustCompile(`<Route[^>]*path=["']([^"']+)["']`)
)

func extractFromFile(inv *Inventory, f scan.File, modules map[string]map[string]struct{}) {
	mod := moduleName(f.RelPath)
	if _, ok := modules[mod]; !ok {
		modules[mod] = map[string]struct{}{}
	}
	lines := strings.Split(f.Content, "\n")
	addFinding := func(dst *[]Finding, kind, name, detail string, line int, evidence string) {
		*dst = append(*dst, Finding{Kind: kind, Name: name, Path: f.RelPath, Line: line, Detail: detail, Evidence: evidence})
	}

	if f.Language == "Go" && reGoMain.MatchString(f.Content) {
		addFinding(&inv.EntryPoints, "entrypoint", "func main", "Go program entry", lineOf(lines, "func main"), "func main")
	}
	if f.Language == "Python" && rePyMain.MatchString(f.Content) {
		addFinding(&inv.EntryPoints, "entrypoint", "__main__", "Python script entry", lineOf(lines, "__main__"), "if __name__")
	}
	if f.Language == "Java" && reJavaMain.MatchString(f.Content) {
		addFinding(&inv.EntryPoints, "entrypoint", "main", "Java main method", lineOf(lines, "static void main"), "public static void main")
	}
	base := path.Base(f.RelPath)
	if base == "main.go" || base == "main.py" || base == "index.js" || base == "index.tsx" || base == "App.tsx" || base == "app.py" || base == "server.js" {
		addFinding(&inv.EntryPoints, "entrypoint", base, "conventional entry filename", 1, base)
	}
	if reJSEntry.MatchString(f.Content) {
		addFinding(&inv.EntryPoints, "entrypoint", "runtime-start", "UI or HTTP server bootstrap call", 1, reJSEntry.FindString(f.Content))
	}

	for i, line := range lines {
		ln := i + 1
		for _, re := range []*regexp.Regexp{reEnv, reEnv2, reEnvJS} {
			if m := re.FindStringSubmatch(line); len(m) > 1 {
				addFinding(&inv.EnvNames, "env", m[1], "environment variable name", ln, strings.TrimSpace(line))
			}
		}
		if reDB.MatchString(line) || (f.Language == "SQL" && reSQL.MatchString(line)) {
			addFinding(&inv.Databases, "database", firstMatch(line), "possible persistence usage", ln, strings.TrimSpace(line))
		}
		if reHTTPClient.MatchString(line) {
			addFinding(&inv.ExternalCalls, "http-client", firstMatch(line), "outbound HTTP usage", ln, strings.TrimSpace(line))
		}
		if reMsg.MatchString(line) {
			addFinding(&inv.Messaging, "messaging", firstMatch(line), "possible broker usage", ln, strings.TrimSpace(line))
		}
		if reCache.MatchString(line) {
			addFinding(&inv.Caching, "cache", firstMatch(line), "possible cache usage", ln, strings.TrimSpace(line))
		}
		if reLog.MatchString(line) && len(inv.Logging) < 40 {
			addFinding(&inv.Logging, "logging", firstMatch(line), "logging call", ln, strings.TrimSpace(line))
		}
		if m := reRoute.FindStringSubmatch(line); len(m) > 1 && looksLikePath(m[1]) {
			inv.APIs = append(inv.APIs, API{Method: guessMethod(line), Path: m[1], File: f.RelPath, Line: ln, Symbol: strings.TrimSpace(line)})
		}
		if m := reSpring.FindStringSubmatch(line); len(m) > 2 {
			inv.APIs = append(inv.APIs, API{Method: strings.ToUpper(m[1]), Path: m[2], File: f.RelPath, Line: ln})
		}
		if m := reFlask.FindStringSubmatch(line); len(m) > 2 {
			inv.APIs = append(inv.APIs, API{Method: strings.ToUpper(m[1]), Path: m[2], File: f.RelPath, Line: ln})
		}
		if m := reReactRoute.FindStringSubmatch(line); len(m) > 1 {
			inv.APIs = append(inv.APIs, API{Method: "UI", Path: m[1], File: f.RelPath, Line: ln})
		}

		extractSymbol(inv, f, line, ln)
		if imp := extractImport(f, line); imp != "" {
			inv.Imports = append(inv.Imports, ImportEdge{From: f.RelPath, Import: imp, Line: ln})
			if dep := localDep(mod, imp); dep != "" {
				modules[mod][dep] = struct{}{}
			}
		}
	}

	if man := parseManifest(f); man != nil {
		inv.Manifests = append(inv.Manifests, *man)
		for _, d := range man.Dependencies {
			inv.Dependencies = append(inv.Dependencies, Dependency{Name: d, Ecosystem: man.Ecosystem, Source: f.RelPath})
		}
	}

	inv.EnvNames = uniqueFindings(inv.EnvNames)
	inv.EntryPoints = uniqueFindings(inv.EntryPoints)
}

func extractSymbol(inv *Inventory, f scan.File, line string, ln int) {
	if len(inv.Symbols) > 400 {
		return
	}
	switch f.Language {
	case "Go":
		if m := reGoType.FindStringSubmatch(line); len(m) > 2 {
			inv.Symbols = append(inv.Symbols, Symbol{Kind: m[2], Name: m[1], Path: f.RelPath, Line: ln, Language: f.Language})
		}
		if m := reGoFunc.FindStringSubmatch(line); len(m) > 2 {
			inv.Symbols = append(inv.Symbols, Symbol{Kind: "func", Name: m[2], Path: f.RelPath, Line: ln, Language: f.Language})
		}
	case "Python":
		if m := rePyClass.FindStringSubmatch(line); len(m) > 1 {
			inv.Symbols = append(inv.Symbols, Symbol{Kind: "class", Name: m[1], Path: f.RelPath, Line: ln, Language: f.Language})
		}
		if m := rePyDef.FindStringSubmatch(line); len(m) > 1 {
			inv.Symbols = append(inv.Symbols, Symbol{Kind: "func", Name: m[1], Path: f.RelPath, Line: ln, Language: f.Language})
		}
	case "Java", "Kotlin":
		if m := reJavaType.FindStringSubmatch(line); len(m) > 2 {
			inv.Symbols = append(inv.Symbols, Symbol{Kind: m[1], Name: m[2], Path: f.RelPath, Line: ln, Language: f.Language})
		}
	case "JavaScript", "TypeScript", "React":
		if m := reJSFunc.FindStringSubmatch(line); len(m) > 1 {
			name := m[1]
			if name == "" && len(m) > 2 {
				name = m[2]
			}
			if name != "" {
				inv.Symbols = append(inv.Symbols, Symbol{Kind: "func", Name: name, Path: f.RelPath, Line: ln, Language: f.Language})
			}
		}
	}
}

func extractImport(f scan.File, line string) string {
	switch f.Language {
	case "Go":
		if m := reImportGo.FindStringSubmatch(line); len(m) > 1 && strings.Contains(f.Content, "import") {
			return m[1]
		}
	case "Python":
		if m := reImportPy.FindStringSubmatch(line); len(m) > 1 {
			if m[1] != "" {
				return m[1]
			}
			return m[2]
		}
	case "JavaScript", "TypeScript", "React":
		if m := reImportJS.FindStringSubmatch(line); len(m) > 1 {
			if m[1] != "" {
				return m[1]
			}
			return m[2]
		}
	case "Java":
		if m := reImportJava.FindStringSubmatch(line); len(m) > 1 {
			return m[1]
		}
	}
	return ""
}

func parseManifest(f scan.File) *Manifest {
	base := path.Base(f.RelPath)
	switch base {
	case "go.mod":
		m := &Manifest{Path: f.RelPath, Ecosystem: "Go"}
		for _, line := range strings.Split(f.Content, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "module ") {
				m.Name = strings.TrimSpace(strings.TrimPrefix(line, "module "))
			}
			if strings.HasPrefix(line, "require ") || (strings.Contains(line, " ") && !strings.HasPrefix(line, "module") && !strings.HasPrefix(line, "go ") && !strings.HasPrefix(line, "//") && line != ")" && line != "require (") {
				fields := strings.Fields(line)
				if len(fields) >= 1 && strings.Contains(fields[0], ".") {
					m.Dependencies = append(m.Dependencies, fields[0])
				}
			}
		}
		return m
	case "package.json":
		m := &Manifest{Path: f.RelPath, Ecosystem: "JavaScript"}
		var raw map[string]any
		if json.Unmarshal([]byte(f.Content), &raw) == nil {
			if n, ok := raw["name"].(string); ok {
				m.Name = n
			}
			for _, key := range []string{"dependencies", "devDependencies"} {
				if deps, ok := raw[key].(map[string]any); ok {
					for name := range deps {
						m.Dependencies = append(m.Dependencies, name)
					}
				}
			}
			sort.Strings(m.Dependencies)
		}
		return m
	case "requirements.txt":
		m := &Manifest{Path: f.RelPath, Ecosystem: "Python"}
		for _, line := range strings.Split(f.Content, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			name := strings.FieldsFunc(line, func(r rune) bool { return r == '=' || r == '>' || r == '<' || r == '[' })[0]
			m.Dependencies = append(m.Dependencies, strings.TrimSpace(name))
		}
		return m
	case "pom.xml":
		m := &Manifest{Path: f.RelPath, Ecosystem: "Java", Name: "maven"}
		re := regexp.MustCompile(`<artifactId>([^<]+)</artifactId>`)
		for _, match := range re.FindAllStringSubmatch(f.Content, -1) {
			m.Dependencies = append(m.Dependencies, match[1])
		}
		return m
	}
	return nil
}

func moduleName(rel string) string {
	parts := strings.Split(rel, "/")
	if len(parts) == 1 {
		return "."
	}
	return parts[0]
}

func localDep(mod, imp string) string {
	imp = strings.TrimPrefix(imp, "./")
	imp = strings.TrimPrefix(imp, "../")
	if imp == "" || strings.Contains(imp, ".") && !strings.HasPrefix(imp, ".") {
		// still allow relative JS imports handled above
	}
	if strings.HasPrefix(imp, ".") {
		return mod
	}
	first := strings.Split(imp, "/")[0]
	if first == mod {
		return first
	}
	return ""
}

func lineOf(lines []string, needle string) int {
	for i, l := range lines {
		if strings.Contains(l, needle) {
			return i + 1
		}
	}
	return 1
}

func firstMatch(line string) string {
	s := strings.TrimSpace(line)
	if len(s) > 80 {
		return s[:80]
	}
	return s
}

func looksLikePath(p string) bool {
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "*")
}

func guessMethod(line string) string {
	u := strings.ToUpper(line)
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE", "GET"} {
		if strings.Contains(u, m) {
			return m
		}
	}
	return "ANY"
}

func uniqueFindings(in []Finding) []Finding {
	seen := map[string]struct{}{}
	var out []Finding
	for _, f := range in {
		key := f.Kind + "|" + f.Name + "|" + f.Path
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, f)
	}
	return out
}
