package dm

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
)

// Keys identify the actual resource across profiles, not a connection alias.
// Only a mutual, explicit declaration permits concurrent use.
type resourceUse struct {
	Kind  string `json:"kind"`
	Key   string `json:"key"`
	Mode  string `json:"mode"`
	Stage string `json:"stage,omitempty" yaml:"stage,omitempty"`
}
type resourceIssue struct {
	Target   string      `json:"instance_id" yaml:"instance_id"`
	Owner    string      `json:"owner"`
	Resource resourceUse `json:"resource"`
	Options  []string    `json:"options"`
}

func validatePlacement(p placement, h environment) error {
	if p.PortEnd != 0 && (p.PortEnd < p.Port || p.PortEnd > 65535 || p.Port == 0 || p.Source != "workspace" || h.Kind != "local") {
		return errors.New("自动端口范围仅限本地实例")
	}
	if p.Source == "workspace" && p.Resources == nil {
		return errors.New("需声明实际资源 resources，核实无共享依赖后可显式填写 []")
	}
	for _, u := range p.Resources {
		if valid(u.Kind) != nil || u.Kind == "port" || u.Kind != strings.ToLower(u.Kind) || strings.TrimSpace(u.Key) == "" || strings.TrimSpace(u.Key) != u.Key || len(u.Key) > 300 ||
			!slices.Contains([]string{"shared", "exclusive"}, u.Mode) || !slices.Contains([]string{"", "acceptance"}, u.Stage) ||
			strings.ContainsAny(u.Key, "\r\n\t\\") || strings.ContainsAny(strings.ReplaceAll(u.Key, "{instance}", ""), "{}") ||
			slices.Contains(strings.Split(u.Key, "/"), "..") {
			return errors.New("资源声明无效，请核对类型、实际标识、共享方式及占用阶段")
		}
	}
	return nil
}
func overlapUse(a, b resourceUse) bool {
	if a.Kind != b.Kind || a.Mode == "shared" && b.Mode == "shared" {
		return false
	}
	x, y := strings.TrimRight(strings.ToLower(a.Key), "/"), strings.TrimRight(strings.ToLower(b.Key), "/")
	return x == y || a.Kind == "path" && (strings.HasPrefix(x, y+"/") || strings.HasPrefix(y, x+"/"))
}
func loginUse(u resourceUse) bool {
	return u.Kind == "sso" || u.Kind == "account"
}

func (live instances) issues(run *instanceRun, active string, acquire bool) []resourceIssue {
	var out []resourceIssue
	id := run.Target.ID
	for _, other := range keys(live) {
		prior := live[other]
		if prior.Version == "" || id == other {
			continue
		}
		for _, use := range run.Claims {
			if !acquire && use.Stage == "acceptance" {
				continue
			}
			for _, claim := range prior.Run.Claims {
				if claim.Stage == "acceptance" && other != active && prior.Hold == "" {
					continue
				}
				if overlapUse(use, claim) {
					opts := []string{"选择已核实的隔离方案", "等待占用释放", "保留现场"}
					if loginUse(use) {
						opts = []string{"继续独立检查，真实登录排队", "选择另一套已授权的入口和账号", "暂缓真实登录"}
					}
					out = append(out, resourceIssue{id, other, use, opts})
					break
				}
			}
		}
	}
	return out
}

func localPortAvailable(port int) bool {
	l, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if e != nil {
		return false
	}
	_ = l.Close()
	return true
}

func (live instances) assignResources(spec *opsSpec, active string) []resourceIssue {
	run := spec.Run
	id := run.Target.ID
	old := live[id]
	// Preserve the allocation on updates and retries. Never move an already
	// running process just because its port is (correctly) reported busy.
	for _, n := range spec.Order {
		b := spec.Placements[n]
		for i := range b.Resources {
			b.Resources[i].Key = strings.ReplaceAll(b.Resources[i].Key, "{instance}", id)
			if !slices.Contains(run.Claims, b.Resources[i]) {
				run.Claims = append(run.Claims, b.Resources[i])
			}
		}
		if b.Port != 0 && b.Source == "workspace" {
			host := spec.Hosts[b.Host]
			address := host.Address
			if host.Kind == "local" {
				address = "local"
			}
			start, end := b.Port, max(b.Port, b.PortEnd)
			if old.Version != "" {
				saved := old.Run.Ports[n]
				if saved < start || saved > end {
					return []resourceIssue{{id, id, resourceUse{"port", n, "exclusive", ""}, []string{"核对实例端口记录"}}}
				}
				start, end = saved, saved
			}
			var issue resourceIssue
			for port := start; port <= end; port++ {
				use := resourceUse{"port", fmt.Sprintf("%s:%d", address, port), "exclusive", ""}
				owner := ""
				for _, other := range keys(live) {
					if other != id && live[other].Version != "" && slices.Contains(live[other].Run.Claims, use) {
						owner = other
						break
					}
				}
				if slices.Contains(run.Claims, use) {
					owner = id
				}
				if owner == "" && old.Version == "" && host.Kind == "local" && !localPortAvailable(port) {
					owner = "external"
				}
				if owner == "" {
					b.Port = port
					run.Ports[n] = port
					run.Claims = append(run.Claims, use)
					issue = resourceIssue{}
					break
				}
				issue = resourceIssue{id, owner, use, []string{"调整已授权端口范围", "等待端口释放", "保留现场"}}
			}
			if issue.Owner != "" {
				return []resourceIssue{issue}
			}
		}
		spec.Placements[n] = b
	}
	return live.issues(run, active, false)
}

func (w *workspace) activeInstance() (string, error) {
	a, e := w.acceptance()
	if e != nil || a.Active == nil {
		return "", e
	}
	if a.Active.Instance == "" {
		return "legacy", nil
	}
	return a.Active.Instance, nil
}

type holdArgs struct {
	Instance string `json:"instance_id"`
	Reason   string `json:"reason"`
	Release  bool   `json:"release"`
	Confirm  bool   `json:"confirm"`
}

func holdInstance(w *workspace, a holdArgs) (any, error) {
	if e := w.runtimeOwner(); e != nil {
		return nil, e
	}
	if e := w.checkInterrupted(); e != nil {
		return nil, e
	}
	if e := approval(a.Confirm); e != nil {
		return nil, e
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	id := a.Instance
	r := live[id]
	if r.Version == "" {
		return nil, errors.New("请选择运行中的实例")
	}
	active, e := w.activeInstance()
	if e != nil {
		return nil, e
	}
	if active == id || active == "legacy" {
		return nil, errors.New("验收未释放")
	}
	if a.Release {
		if r.Hold == "" {
			return nil, errors.New("没有人工占用")
		}
		r.Hold = ""
	} else {
		if r.Hold != "" || a.Reason == "" || safeText(a.Reason) != nil {
			return nil, errors.New("已有占用或缺少脱敏用途")
		}
		if conflicts := live.issues(r.Run, active, true); len(conflicts) > 0 {
			return Object{"state": "blocked", "issues": conflicts}, nil
		}
		r.Hold = a.Reason
	}
	live[id] = r
	return r, w.save(instancesFile, live)
}
