package dm

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Evidence is a hint for the operator, never an instruction to run a file.
// Return relative paths and service names, not commands, env vars or snippets.
type runtimeHint struct {
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Service string `json:"service,omitempty"`
	Runtime string `json:"runtime"`
}
type runtimeEvidence struct {
	Candidates map[string][]string `json:"candidates,omitempty"`
	Conflicts  []string            `json:"conflicts,omitempty"`
	Hints      []runtimeHint       `json:"hints"`
	Review     []string            `json:"review,omitempty"`
	Containers []containerHint     `json:"containers,omitempty"`
	Docker     string              `json:"docker"`
	Options    []string            `json:"options"`
	Stamp      string              `json:"stamp"`
}
type runtimeReport struct {
	Mode     string `json:"mode,omitempty" yaml:"mode,omitempty"`
	Database string `json:"database,omitempty" yaml:"database,omitempty"`

	runtimeEvidence
	Profile  string               `json:"profile"`
	Declared map[string]placement `json:"declared"`
	Selected runtimeSelection     `json:"selected"`
	Missing  []string             `json:"missing,omitempty"`
	State    string               `json:"state"`
	Plan     string               `json:"plan"`
	Next     string               `json:"next"`
}

// Only evidence tied to a service can suggest its launch method. A generic
// Dockerfile, a name-only container match and driver availability cannot.
func (d *runtimeEvidence) summarize() {
	d.Candidates = map[string][]string{}
	add := func(id, mode string) {
		if id != "" && !slices.Contains(d.Candidates[id], mode) {
			d.Candidates[id] = append(d.Candidates[id], mode)
		}
	}
	for _, h := range d.Hints {
		add(h.Service, h.Runtime)
	}
	for _, c := range d.Containers {
		if c.Match == "workspace" {
			add(c.Service, c.Runtime)
		}
	}
	for _, id := range keys(d.Candidates) {
		slices.Sort(d.Candidates[id])
		if len(d.Candidates[id]) > 1 {
			d.Conflicts = append(d.Conflicts, id)
		}
	}
}

var (
	composeLine     = regexp.MustCompile(`(?i)\bdocker(?:\.exe)?(?:-|\s+)compose\b`)
	dockerLine      = regexp.MustCompile(`(?i)\bdocker(?:\.exe)?\s+(?:container\s+)?(?:run|start|restart)\b`)
	nativeLine      = regexp.MustCompile(`(?i)\b(?:start-process|uvicorn|gunicorn|dotnet\s+run|java\s+-jar|cargo(?:\.exe)?\s+run|go\s+run|python3?\s+\S+\.py|node\s+\S+\.[cm]?js|(?:npm|pnpm|yarn)\s+(?:run\s+)?(?:dev|start)|(?:api|worker|server)\.exe)\b`)
	recipeName      = regexp.MustCompile(`^([a-zA-Z0-9_.-]+)(?:[ \t]+[^#]*)?:(?:$|\s)`)
	powerShellLoop  = regexp.MustCompile(`(?i)^foreach\s*\(\s*(\$\w+)\s+in\s+@?\(?([^)]{1,512})\)\s*\)?\s*\{`)
	powerShellStart = regexp.MustCompile(`(?i)\bstart-[\w-]+\s`)
	serviceName     = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(api|worker|web|redis|postgres(?:ql)?|mysql|temporal|server|backend|frontend)(?:[^a-z0-9]|$)`)
)

func (d *runtimeEvidence) inspect(rel string, data []byte) {
	add := func(id, mode string, line int) {
		if id != "" && (valid(id) != nil || safeText(id) != nil) {
			return
		}
		for i := len(d.Hints) - 1; i >= 0 && d.Hints[i].Path == rel; i-- {
			if h := d.Hints[i]; h.Service == id && h.Runtime == mode {
				return
			}
		}
		if len(d.Hints) < 256 {
			d.Hints = append(d.Hints, runtimeHint{rel, line, id, mode})
		}
	}
	name := strings.ToLower(filepath.Base(rel))
	switch {
	case strings.HasPrefix(name, "dockerfile"):
		add(runtimeService(strings.TrimPrefix(name, "dockerfile.")), "docker", 0)
		return
	case strings.Contains(name, "compose") && (strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")):
		add("", "compose", 0)
		var doc struct{ Services map[string]yaml.Node }
		if yaml.Unmarshal(data, &doc) != nil {
			d.Review = append(d.Review, rel)
			return
		}
		for _, id := range keys(doc.Services) {
			add(id, "compose", doc.Services[id].Line)
		}
		return
	}
	recipe := ""
	lines := bytes.Split(data, []byte("\n"))
	for line, b := range lines {
		s := string(b)
		if name == "justfile" || name == ".justfile" || name == "makefile" {
			if m := recipeName.FindStringSubmatch(s); m != nil {
				recipe = m[1]
			}
		}
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if strings.HasSuffix(name, ".ps1") && strings.HasPrefix(strings.ToLower(s), "foreach") {
			inspectLauncherLoop(lines, line, add)
		}
		// In prose a single sentence can describe different services.
		if strings.HasSuffix(name, ".md") {
			for _, phrase := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("，。；;", r) }) {
				mode := ""
				switch {
				case composeLine.MatchString(phrase):
					mode = "compose"
				case strings.Contains(strings.ToLower(phrase), "docker"):
					mode = "docker"
				case strings.Contains(phrase, "本机运行") || strings.Contains(phrase, "本地进程") || nativeLine.MatchString(phrase):
					mode = "native"
				}
				if mode != "" {
					for _, m := range serviceName.FindAllStringSubmatch(phrase, 10) {
						add(strings.ToLower(m[1]), mode, line+1)
					}
				}
			}
			continue
		}
		id := runtimeService(recipe)
		if id == "" {
			id = runtimeService(s)
		}
		if id == "" {
			id = runtimeService(name)
		}
		if id == "" && recipe != "" {
			id = strings.TrimPrefix(strings.TrimPrefix(recipe, "run-"), "start-")
		}
		switch {
		case composeLine.MatchString(s):
			add(id, "compose", line+1)
		case dockerLine.MatchString(s):
			add(id, "docker", line+1)
		case nativeLine.MatchString(s):
			add(id, "native", line+1)
		}
	}
}

// Recognize a common Windows launcher pattern without evaluating scripts.
// A list of names alone (for example a stop or health loop) is not evidence.
func inspectLauncherLoop(lines [][]byte, line int, add func(string, string, int)) {
	header := string(lines[line])
	m := powerShellLoop.FindStringSubmatch(strings.TrimSpace(header))
	if m == nil {
		return
	}
	indent := len(header) - len(strings.TrimLeft(header, " \t"))
	exe := strings.ToLower(m[1]) + ".exe"
	for i := line + 1; i < min(len(lines), line+33); i++ {
		raw := string(lines[i])
		cmd := strings.TrimLeft(raw, " \t")
		if len(raw)-len(cmd) <= indent && strings.HasPrefix(cmd, "}") {
			return
		}
		if strings.HasPrefix(cmd, "#") || !powerShellStart.MatchString(cmd) || !strings.Contains(strings.ToLower(cmd), exe) {
			continue
		}
		for _, id := range serviceName.FindAllStringSubmatch(m[2], 16) {
			add(strings.ToLower(id[1]), "native", i+1)
		}
		return
	}
}

func runtimeService(v string) string {
	if m := serviceName.FindStringSubmatch(v); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

func runtimeCandidate(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "dockerfile", "justfile", ".justfile", "makefile", "readme.md", "contributing.md", "agents.md", "package.json":
		return true
	}
	if strings.HasPrefix(n, "dockerfile.") {
		return true
	}
	if strings.HasPrefix(n, "compose.") || strings.HasPrefix(n, "docker-compose.") {
		return strings.HasSuffix(n, ".yml") || strings.HasSuffix(n, ".yaml")
	}
	switch filepath.Ext(n) {
	case ".sh", ".ps1", ".bash", ".py", ".cmd", ".bat", ".js", ".mjs":
		return strings.HasPrefix(n, "start") || strings.HasPrefix(n, "run") || strings.HasPrefix(n, "dev") || strings.HasPrefix(n, "launch") || strings.HasPrefix(n, "worker")
	}
	return false
}

// Read a bounded set of manifests and launcher directories. Never walk Git,
// dependencies, volume data or the machine's user profile.
func (w *workspace) runtimeEvidence(roots []string, containers bool) runtimeEvidence {
	d := runtimeEvidence{Hints: []runtimeHint{}, Docker: "not_checked", Options: []string{"docker", "compose", "native", "existing"}}
	stamps := map[string]string{}
	slices.Sort(roots)
	dirs := []string{meta + "/operations/scripts"}
	launchers := map[string]bool{dirs[0]: true}
	for _, root := range slices.Compact(roots) {
		scripts := filepath.ToSlash(filepath.Join(root, "scripts"))
		launchers[scripts] = true
		dirs = append(dirs, root, scripts, filepath.Join(root, "deploy"), filepath.Join(root, "deploy/develop"))
	}
	seen := map[string]bool{}
	for i := 0; i < len(dirs); i++ {
		rel := filepath.ToSlash(dirs[i])
		if seen[rel] {
			continue
		}
		seen[rel] = true
		base := w.Root
		if rel != "." {
			p, e := w.path(rel)
			if e != nil {
				d.Review = append(d.Review, rel)
				continue
			}
			base = p
		}
		entries, e := optionalDir(base)
		if e != nil {
			d.Review = append(d.Review, rel)
			continue
		}
		for _, item := range entries {
			name := item.Name()
			if protected(name) || privateFolder(name) || safeText(name) != nil {
				continue
			}
			file := filepath.Join(base, name)
			path := w.rel(file)
			if item.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				if launchers[rel] || runtimeCandidate(name) {
					d.Review = append(d.Review, path)
				}
				continue
			}
			if item.IsDir() && launchers[rel] && len(dirs) < 96 {
				dirs = append(dirs, path)
				continue
			}
			adapter := strings.HasPrefix(rel, meta+"/operations/scripts") && slices.Contains([]string{".ps1", ".cmd", ".sh", ".py", ".js", ".bat"}, strings.ToLower(filepath.Ext(name)))
			if !runtimeCandidate(name) && !adapter || item.IsDir() {
				continue
			}
			if len(stamps) >= 96 {
				d.Review = append(d.Review, "扫描达到 96 文件上限")
				i = len(dirs)
				break
			}
			data, e := w.manifestBytes(path)
			if e != nil {
				d.Review = append(d.Review, path)
				continue
			}
			stamps[path] = digest(data)
			d.inspect(path, data)
		}
	}
	d.Stamp = fingerprint(stamps)
	if containers {
		d.Docker, d.Containers = w.dockerInventory(roots)
	}
	d.summarize()
	return d
}

func (w *workspace) manifestBytes(rel string) ([]byte, error) {
	p, e := w.path(rel)
	if e != nil {
		return nil, e
	}
	st, e := os.Lstat(p)
	const limit = 512 << 10
	if e != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errors.New("需人工核对运行文件")
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func discoverRuntime(w *workspace, in runtimeArgs) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	return w.discover(in)
}

func (w *workspace) discover(in runtimeArgs) (runtimeReport, error) {
	d := runtimeReport{Profile: in.Profile, State: "ready", Next: "按服务核对发现的证据与现场，再用 ops inspect 审查脚本。"}
	if d.Profile == "" {
		d.Profile = w.Config.Operations.Default
	}
	if e := valid(d.Profile); e != nil {
		return d, e
	}
	var config profileSettings
	if e := w.read("operations/profiles/"+d.Profile+".yaml", &config); e != nil {
		return d, e
	}
	d.Declared = config.Services
	d.Mode, d.Database = config.Mode, config.Database
	// Keep declarations separate so a user can replace a prior selection.
	var err error
	if d.Selected, err = w.savedRuntimes(d.Profile); err != nil {
		return d, err
	}
	c, e := w.catalog()
	if e != nil {
		return d, e
	}
	roots := []string{"."}
	var j journal
	if err = optional(w.read(journalFile, &j)); err != nil {
		return d, err
	}
	for key, state := range j.Moves {
		_, path, ok := strings.Cut(key, " -> ")
		if ok && state == "verified" && strings.HasPrefix(path, localRuntime) && localTarget(path) {
			if file, e := w.path(path); e == nil {
				if st, e := os.Lstat(file); e == nil && st.Mode().IsRegular() {
					path = filepath.ToSlash(filepath.Dir(path))
				}
			}
			roots = append(roots, path)
		}
	}
	for _, id := range keys(c.Repos) {
		roots = append(roots, c.Repos[id].Path)
	}
	for _, id := range in.Tasks {
		t, err := w.task(id)
		if err != nil {
			return d, err
		}
		for _, repo := range keys(t.Repos) {
			if path := t.Repos[repo].Worktree; path != "" {
				roots = append(roots, path)
			}
		}
	}
	d.runtimeEvidence = w.runtimeEvidence(roots, in.Containers)
	for _, id := range keys(d.Declared) {
		b := d.Declared[id]
		if b.Source == "preview" || b.Source != "existing" && b.Runtime == "" && d.Selected.Services[id] == "" || b.Runtime != "" && validateRuntimes(map[string]string{id: b.Runtime}, d.Declared) != nil {
			d.Missing = append(d.Missing, id)
		}
	}
	if len(d.Missing) > 0 || validateRuntimes(d.Selected.Services, d.Declared) != nil {
		d.State = "needs_choice"
		d.Next = "按服务弹框对齐运行方式，旧 preview 来源需先适配为 workspace。"
	}
	if len(d.Declared) == 0 {
		d.State = "setup_required"
		d.Next = "尚未登记可运行服务。可先 ops choose 保存意图，再适配服务和探测脚本。禁止直接运行旧脚本。"
	}
	if len(d.Conflicts) > 0 && d.State != "ready" {
		d.Next += " 发现同一服务有多种启动方式，列出依据供用户选择。"
	}
	if e := safeObject(d); e != nil {
		return d, e
	}
	d.Plan = fingerprint([]any{d, in.Tasks})
	return d, nil
}
