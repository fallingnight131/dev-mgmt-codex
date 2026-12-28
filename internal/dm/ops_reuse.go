package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// The full trust hash remains authoritative. Per-part hashes explain changes
// without copying scripts, connection values or credentials into the receipt.
func (s opsSpec) parts() map[string]string {
	p := map[string]string{"connections": s.Connections}
	if s.Database != "" || s.Mode != "" {
		p["mode_database"] = fingerprint([]string{s.Mode, s.Database})
	}
	for file, h := range s.Scripts {
		p["script/"+file] = h
	}
	for id, v := range s.Services {
		p["service/"+id] = fingerprint(v)
	}
	for id, v := range s.Hosts {
		p["environment/"+id] = fingerprint(v)
	}
	for id, v := range s.Placements {
		p["placement/"+id] = fingerprint(v)
	}
	return p
}

type profileReview struct {
	Trusted bool     `json:"trusted"`
	Changed []string `json:"changed,omitempty"`
}

func diffParts(old, next map[string]string) []string {
	var changed []string
	for k, v := range next {
		if old[k] != v {
			changed = append(changed, k)
		}
	}
	for k := range old {
		if _, ok := next[k]; !ok {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	return changed
}

func (w *workspace) reviewProfile(s opsSpec) profileReview {
	var prior trust
	if e := w.read("local/trust/"+s.Profile+".yaml", &prior); e != nil {
		return profileReview{Changed: []string{"unverified_profile"}}
	}
	if prior.Hash == s.Hash {
		return profileReview{Trusted: true}
	}
	changed := diffParts(prior.Parts, s.parts())
	if len(prior.Parts) == 0 || len(changed) == 0 {
		changed = []string{"profile_hash"}
	}
	return profileReview{Changed: changed}
}

func (s opsSpec) needsBuild() bool {
	for _, n := range s.Order {
		b := s.Placements[n]
		if b.Source == "workspace" && (s.Hosts[b.Host].Kind != "local" || s.Services[n].Update == "build_and_restart" && s.Services[n].Launch != "artifact") {
			return true
		}
	}
	return false
}

type reuseAdvice struct {
	State            string   `json:"state"`
	Profile          string   `json:"profile"`
	VerifiedInstance string   `json:"verified_instance,omitempty" yaml:"verified_instance,omitempty"`
	VerifiedAt       string   `json:"verified_at,omitempty" yaml:"verified_at,omitempty"`
	Changed          []string `json:"changed,omitempty" yaml:"changed,omitempty"`
}

// Advisory only. Planning still validates the bound profile, live resource
// ownership, current worktrees, checkout composition, ports and health.
func adviseReuse(s opsSpec, t runTarget, live instances, structure map[string]string, review profileReview) reuseAdvice {
	a := reuseAdvice{Profile: s.Profile, State: "unverified"}
	if !review.Trusted {
		a.State = "review_required"
		a.Changed = review.Changed
		return a
	}
	if old := live[t.ID]; old.Version != "" && old.Config != s.Hash {
		a.State = "binding_changed"
		return a
	}
	var previous runtimeStatus
	for _, id := range keys(live) {
		r := live[id]
		if r.Config != s.Hash || r.Profile != s.Profile || r.Verified == "" || r.Run == nil || len(r.Structure) == 0 || !slices.Equal(r.Run.Target.Services, t.Services) {
			continue
		}
		if id == t.ID || r.Verified > a.VerifiedAt {
			previous = r
			a.VerifiedAt = r.Verified
			a.VerifiedInstance = id
			if id == t.ID {
				break
			}
		}
	}
	if a.VerifiedInstance == "" {
		return a
	}
	switch {
	case len(structure) == 0:
		a.State = "check_at_plan"
	case fingerprint(previous.Structure) != fingerprint(structure):
		a.State = "structure_changed"
		a.Changed = diffParts(previous.Structure, structure)
	case fingerprint(t) != fingerprint(previous.Run.Target):
		a.State = "parameters_changed"
	default:
		a.State = "reusable"
	}
	return a
}

// Saved atomically with the runtime receipt. A stop does not count as a
// successful startup and must not discard the previous verified layout.
func (r *runtimeStatus) recordVerification(sc scope, prior runtimeStatus) {
	if sc.Args.Stop {
		r.Verified, r.Structure = prior.Verified, prior.Structure
	} else if len(sc.Structure) > 0 {
		r.Verified, r.Structure = now(), sc.Structure
	}
}

func validateStructure(s service) error {
	for repo, list := range s.Structure {
		if !slices.Contains(s.Build, repo) || len(list) > 64 {
			return errors.New("structure_files 需对应构建输入，每个仓库最多 64 项")
		}
		for _, p := range list {
			if len(p) > 512 || protected(p) || strings.ContainsAny(p, "\\[]") {
				return errors.New("启动结构只接受非敏感的具体仓库文件")
			}
			for _, part := range strings.Split(p, "/") {
				if !portable(part) {
					return errors.New("启动结构文件路径不合法")
				}
			}
		}
	}
	return nil
}

// Inspect a bounded manifest list, never a recursive workspace scan. Fixed
// builds use the selected Git tree even if the integration tree doesn't yet
// exist on disk. Live sources include uncommitted manifest edits.
func (w *workspace) structure(s opsSpec, run *instanceRun) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range keys(run.Directories) {
		files := []string{"Cargo.toml", "justfile", "Justfile", "Dockerfile", "compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml", "go.mod", "go.work", "package.json", "pnpm-workspace.yaml", "pyproject.toml"}
		for _, n := range s.Order {
			files = append(files, s.Services[n].Structure[id]...)
		}
		slices.Sort(files)
		files = slices.Compact(files)
		if run.Direct[id] == "" {
			if !objectID(run.Code.Heads[id]) {
				return nil, errors.New("找不到已选版本的仓库提交")
			}
			_, g, e := w.repo(id)
			if e != nil {
				return nil, e
			}
			b, e := g.run(append([]string{"ls-tree", "-z", run.Code.Heads[id], "--"}, files...)...)
			if e != nil {
				return nil, e
			}
			out[id] = fingerprint([]any{files, b})
			continue
		}
		layout := map[string]string{}
		for _, file := range files {
			p, e := w.path(run.Directories[id], file)
			if e != nil {
				return nil, e
			}
			st, e := os.Lstat(p)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
				return nil, fmt.Errorf("请核对启动结构文件 %s/%s，须为不超过 8 MiB 的普通文件", id, file)
			}
			layout[file], e = sumFile(p)
			if e != nil {
				return nil, e
			}
		}
		out[id] = fingerprint([]any{files, layout})
	}
	return out, nil
}
