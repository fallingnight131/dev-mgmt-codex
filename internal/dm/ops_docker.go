package dm

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type containerHint struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Service string `json:"service,omitempty"`
	Runtime string `json:"runtime"`
	Match   string `json:"match"`
}

// Opt in only. Do not inspect env, mounts, logs or internal addresses. Pin a
// local engine for the inventory; never fall through to a remote context.
func (w *workspace) dockerInventory(roots []string) (string, []containerHint) {
	path, err := exec.LookPath("docker")
	if err != nil {
		return "unavailable", nil
	}
	path, err = canonical(path)
	rel, relErr := filepath.Rel(w.Root, path)
	if err != nil || relErr == nil && filepath.IsLocal(rel) {
		return "unavailable", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run := func(args ...string) (string, bool) {
		var b bounded
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = filepath.Dir(path)
		if strings.HasPrefix(args[0], "--host=") {
			cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
				k, _, _ := strings.Cut(kv, "=")
				return strings.EqualFold(k, "DOCKER_CONTEXT") || strings.EqualFold(k, "DOCKER_HOST")
			})
		}
		cmd.Stdout = &b
		cmd.Stderr = io.Discard
		cmd.WaitDelay = time.Second
		e := cmd.Run()
		return strings.TrimSpace(b.buf.String()), e == nil
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" || os.Getenv("DOCKER_CONTEXT") != "" {
		var ok bool
		host, ok = run("context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
		if !ok {
			return "unavailable", nil
		}
	}
	if !strings.HasPrefix(host, "unix:///") && !strings.HasPrefix(host, "npipe:////./pipe/") {
		return "nonlocal_skipped", nil
	}
	format := `{{.Names}}|{{.State}}|{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.service"}}|{{.Label "com.docker.compose.project.working_dir"}}`
	rows, ok := run("--host="+host, "container", "ls", "--all", "--format", format)
	if !ok {
		return "unavailable", nil
	}
	return "checked", w.containerHints(roots, rows)
}

func (w *workspace) containerHints(roots []string, rows string) []containerHint {
	var result []containerHint
	for _, line := range strings.Split(rows, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "|")
		if len(fields) != 5 || valid(fields[0], fields[1]) != nil || safeText(fields[0]) != nil {
			continue
		}
		name, state, project, svc, dir := fields[0], fields[1], fields[2], fields[3], fields[4]
		mode, match := "docker", ""
		if project != "" {
			mode = "compose"
		}
		if dir != "" {
			rel, err := filepath.Rel(w.Root, filepath.Clean(dir))
			if err == nil && filepath.IsLocal(rel) {
				match = "workspace"
			} else {
				continue
			}
		} else {
			for _, root := range roots {
				prefix := strings.ToLower(filepath.Base(filepath.Join(w.Root, root)))
				if prefix == "" || prefix == "." {
					continue
				}
				n := strings.ToLower(name)
				if strings.EqualFold(project, prefix) || n == prefix || strings.HasPrefix(n, prefix+"-") || strings.HasPrefix(n, prefix+"_") {
					match = "name_only"
					break
				}
			}
		}
		if match == "" {
			continue
		}
		if valid(svc) != nil || safeText(svc) != nil {
			svc = ""
		}
		result = append(result, containerHint{name, state, svc, mode, match})
	}
	slices.SortFunc(result, func(a, b containerHint) int { return strings.Compare(a.Name, b.Name) })
	return result
}
