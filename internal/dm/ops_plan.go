package dm

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"
)

type opsPlanArgs struct {
	Only       []string    `json:"only,omitempty" yaml:"only,omitempty"`
	Delegate   bool        `json:"delegate_once,omitempty" yaml:"delegate_once,omitempty"`
	Compatible bool        `json:"compatible,omitempty" yaml:"compatible,omitempty"`
	Request    string      `json:"request_id,omitempty" yaml:"request_id,omitempty"`
	Action     string      `json:"action,omitempty" yaml:"action,omitempty"`
	Targets    []runTarget `json:"targets,omitempty" yaml:"targets,omitempty"`
	Choice     string      `json:"choice,omitempty" yaml:"choice,omitempty"`
	Profile    string      `json:"profile"`
	Stop       bool        `json:"stop"`
	Restart    []string    `json:"restart"`
}
type buildOutput struct {
	Path string `json:"path"`
	SHA  string `json:"sha256" yaml:"sha256"`
}
type job struct {
	Retained bool         `json:"retained,omitempty" yaml:"retained,omitempty"`
	Source   string       `json:"source_version,omitempty" yaml:"source_version,omitempty"`
	BuildKey string       `json:"build_key,omitempty" yaml:"build_key,omitempty"`
	Launch   string       `json:"launch,omitempty" yaml:"launch,omitempty"`
	Note     string       `json:"note,omitempty" yaml:"note,omitempty"`
	Runtime  string       `json:"runtime,omitempty" yaml:"runtime,omitempty"`
	Host     string       `json:"host"`
	Address  string       `json:"address"`
	Action   string       `json:"action"`
	Before   probe        `json:"before"`
	Revision string       `json:"revision"`
	Build    bool         `json:"build"`
	Output   *buildOutput `json:"output,omitempty" yaml:"output,omitempty"`
}
type scope struct {
	Reuse     map[string]reuseAdvice `json:"reuse,omitempty" yaml:"reuse,omitempty"`
	Structure map[string]string      `json:"structure,omitempty" yaml:"structure,omitempty"`
	Run       *instanceRun           `json:"run,omitempty" yaml:"run,omitempty"`
	Units     []scope                `json:"instances,omitempty" yaml:"instances,omitempty"`
	Issues    []resourceIssue        `json:"issues,omitempty" yaml:"issues,omitempty"`
	Args      opsPlanArgs            `json:"request" yaml:"request"`
	Config    string                 `json:"config"`
	Version   string                 `json:"version"`
	Current   string                 `json:"current"`
	Jobs      map[string]job         `json:"jobs"`
	Order     []string               `json:"order"`
	Prompts   []string               `json:"confirm_hosts" yaml:"confirm_hosts"`
	Shared    []string               `json:"shared"`
	Blocked   []string               `json:"blocked"`
	Tasks     []string               `json:"tasks"`
}
type deployment struct {
	CLI        string            `json:"cli,omitempty" yaml:"cli,omitempty"`
	LeaseState string            `json:"lease_state,omitempty" yaml:"lease_state,omitempty"`
	Planner    string            `json:"planner"`
	ID         string            `json:"id"`
	State      string            `json:"state"`
	Created    string            `json:"created"`
	Expires    string            `json:"expires"`
	Scope      scope             `json:"scope"`
	Key        string            `json:"key"`
	Results    map[string]string `json:"results"`
}

func (d deployment) save(w *workspace) error {
	return w.save("state/operations/deployments/"+d.ID+".yaml", d)
}
func buildFile(id, revision string) string {
	return "state/operations/builds/" + id + "/" + revision + ".yaml"
}
func (w *workspace) checkOutput(r buildOutput) error {
	if !strings.HasPrefix(r.Path, "artifacts/builds/") || len(r.SHA) != 64 {
		return errors.New("构建输出必须在 artifacts/builds 并提供 SHA-256")
	}
	p, e := w.path(r.Path)
	if e != nil {
		return e
	}
	sha, e := sumFile(p)
	if e != nil || sha != r.SHA {
		return errors.New("构建产物缺失或校验值变化")
	}
	return nil
}
func (w *workspace) serviceVersion(spec opsSpec, id string, v *version, jobs map[string]job) (string, error) {
	j := job{}
	e := w.serviceKeys(spec, id, v, jobs, &j)
	return j.Revision, e
}
func (w *workspace) serviceKeys(spec opsSpec, id string, v *version, jobs map[string]job, j *job) error {
	s := spec.Services[id]
	if s.Resolved != nil {
		content := s.Resolved.artifact()
		s.Resolved = &content
	}
	refs := map[string]string{}
	for _, repo := range s.Build {
		if spec.Run != nil && spec.Run.Direct[repo] != "" {
			if len(s.Paths[repo]) == 0 {
				refs[repo] = spec.Run.Direct[repo]
			} else {
				hash, e := w.scopedInputs(spec.Run, repo, s.Paths[repo])
				if e != nil {
					return e
				}
				refs[repo] = hash
			}
			continue
		}
		sha := v.Heads[repo]
		if !objectID(sha) {
			return fmt.Errorf("仓库 %s 缺少候选版本", repo)
		}
		_, g, e := w.repo(repo)
		if e != nil {
			return e
		}
		if len(s.Paths[repo]) == 0 {
			hash, e := g.run("rev-parse", sha+"^{tree}")
			if e != nil {
				return e
			}
			refs[repo] = hash
			continue
		}
		for _, name := range s.Paths[repo] {
			if _, e = within(g.dir, name); e != nil {
				return e
			}
			items, e := g.run("ls-tree", "-z", sha, "--", name)
			if e != nil {
				return e
			}
			if items == "" {
				return fmt.Errorf("%s 的构建输入不存在 %s", id, name)
			}
			refs[repo+"/"+name] = digest([]byte(items))
		}
	}
	deps := map[string]string{}
	for _, name := range s.BuildDeps {
		deps[name] = jobs[name].Revision
		if jobs[name].BuildKey != "" {
			deps[name] = jobs[name].BuildKey
		}
	}
	scripts := map[string]string{}
	for _, argv := range s.Actions {
		scripts[argv[0]] = spec.Scripts[argv[0]]
	}
	if spec.Run == nil {
		j.Revision = fingerprint([]any{id, s, refs, deps, scripts, spec.Placements[id]})
		return nil
	}
	j.Launch = s.Launch
	if s.Launch == "artifact" {
		build := s.Actions["build"]
		if len(build) == 0 {
			return errors.New("artifact 需要独立的构建入口")
		}
		j.BuildKey = fingerprint([]any{id, refs, deps, s.Inputs, build, scripts[build[0]], runtime.GOOS, runtime.GOARCH, spec.Placements[id].Runtime, spec.Mode})
		if s.Resolved != nil {
			j.BuildKey = fingerprint([]any{j.BuildKey, s.Recipe, s.Resolved})
		}
	}
	// Runtime dependencies affect endpoint compatibility, not the build.
	// Do not include unrelated ports, repository HEADs or the whole profile.
	input := []any{id, s, refs, deps, scripts, spec.Placements[id], spec.Run.Target.ID, spec.dependencies(id), spec.Mode, spec.Database, j.BuildKey}
	if s.Launch == "watch" || s.Launch == "source" {
		for _, repo := range s.Build {
			input = append(input, spec.Run.Directories[repo])
		}
	}
	j.Revision = fingerprint(input)
	return nil
}

// An offline service retains its allocation, but another process may have
// taken the port since the last probe. Check it both at plan and cutover.
func (spec opsSpec) offlinePortTaken(id string, p probe) bool {
	b := spec.Placements[id]
	return spec.Run != nil && b.Source == "workspace" && spec.Hosts[b.Host].Kind == "local" &&
		p.State == "absent" && b.Port != 0 && !localPortAvailable(b.Port)
}

func (w *workspace) planScope(in opsPlanArgs, spec opsSpec, a trust) (scope, *version, error) {
	sc := scope{Args: in, Config: spec.Hash, Jobs: map[string]job{}, Order: append([]string{}, spec.Order...), Prompts: []string{}, Shared: []string{}, Blocked: []string{}, Tasks: []string{}}
	if len(spec.Order) == 0 && (spec.Run == nil || len(spec.Run.Target.FilesOnly) == 0) {
		return sc, nil, errors.New("SETUP_REQUIRED 当前运行方案没有服务，请先 ops discover，禁止自行调用旧脚本")
	}
	sc.Args.Profile = spec.Profile
	if sc.Args.Restart == nil {
		sc.Args.Restart = []string{}
	}
	sc.Run = spec.Run
	v, e := w.selectVersion(in, spec, &sc)
	if e != nil {
		return sc, nil, e
	}
	sc.Version = v.ID
	for _, x := range v.Input.Tasks {
		sc.Tasks = append(sc.Tasks, x.ID)
	}
	if frozen, e := w.frozen(); e != nil {
		return sc, nil, e
	} else if frozen && spec.Run == nil {
		sc.Blocked = append(sc.Blocked, "FROZEN 批次正在验收")
	}
	for _, id := range in.Restart {
		if _, ok := spec.Services[id]; !ok {
			return sc, nil, errors.New("未知的重启服务")
		}
	}
	prior, e := w.liveRecord(spec.Run)
	if e != nil {
		return sc, nil, e
	}
	if spec.Run != nil {
		sc.Current = prior.Version
		if !in.Stop {
			sc.Structure, e = w.structure(spec, spec.Run)
			if e != nil {
				return sc, nil, e
			}
		}
	}
	for _, id := range spec.Order {
		s, b := spec.Services[id], spec.Placements[id]
		env := spec.Hosts[b.Host]
		before, e := w.probe(spec, id)
		if e != nil {
			return sc, nil, fmt.Errorf("%s: %w", id, e)
		}
		rec := prior.Services[id]
		selected := in.selected(id, s)
		parked := rec.State == "stopped" && (!slices.Contains(in.Only, id) || in.Stop)
		if !parked && selected && !in.Stop && spec.offlinePortTaken(id, before) {
			sc.Blocked = append(sc.Blocked, id+" 声明的实例已离线，但端口仍被占用，请核实实际进程")
		}
		if spec.Run != nil && b.Source == "workspace" && before.State != "absent" {
			rec := prior.Services[id]
			if prior.Version == "" || !rec.Managed || !rec.matches(before) {
				sc.Blocked = append(sc.Blocked, id+" 实例归属或实际版本发生变化，请先核对")
			}
		}
		j := job{Runtime: b.Runtime, Host: b.Host, Address: env.Address, Before: before, Action: "reuse", Revision: before.Revision}
		if s.Update == "reuse" {
			if before.State != "healthy" && !in.Stop {
				sc.Blocked = append(sc.Blocked, id+" 外部依赖不可用")
			}
			sc.Jobs[id] = j
			continue
		}
		j.Source = v.ID
		j.Launch = s.Launch
		if parked {
			j.Action = "off"
			j.Note = "保留原先停用状态"
			if before.State != "absent" {
				sc.Blocked = append(sc.Blocked, id+" 已停用但现场仍有进程")
			}
			sc.Jobs[id] = j
			continue
		}
		if !in.Stop {
			if e = w.serviceKeys(spec, id, v, sc.Jobs, &j); e != nil {
				return sc, nil, e
			}
		}
		if before.State != "absent" && s.Launch == "watch" && prior.Run != nil && !watchMatches(before, s, prior.Run) {
			sc.Blocked = append(sc.Blocked, id+" 开发服务器目录与已登记工作树不符")
		}
		if prior.Version != "" && !selected {
			if before.State != "healthy" {
				sc.Blocked = append(sc.Blocked, id+" 未选择且当前不健康，请核实实际范围")
			}
			if !in.Stop && before.Revision != j.Revision {
				if in.Action == "switch" && (s.Launch != "artifact" || !in.Compatible) || !in.keepVersion() && !s.Persistent && !in.Compatible {
					sc.Blocked = append(sc.Blocked, id+" 输入同时变化，请联动更新或先核实保留版本的兼容性")
				}
				j.Retained = true
			}
			j.retain(rec, prior.Version)
			sc.Jobs[id] = j
			continue
		}
		if in.keepVersion() && rec.Revision != "" {
			if s.Update == "build_and_restart" || before.State == "healthy" && in.Action == "restore" {
				j.Retained = rec.Revision != j.Revision
				j.retain(rec, prior.Version)
			} else if spec.Run != nil && len(spec.Run.Direct) > 0 && rec.Revision != j.Revision {
				j.Note = "实时目录已变化，使用相同工作树当前已保存内容"
			}
		}
		rebuild := in.Action == "rebuild" && s.Update == "build_and_restart"
		if s.Launch == "combined" {
			j.Note = "旧入口在启动时隐式构建，请明确选择更新或先拆分入口"
		} else if s.Launch == "" && j.Note == "" {
			j.Note = "旧脚本未声明启动能力，请核实是否含隐式编译"
		}
		switch {
		case in.Stop:
			if before.State != "absent" {
				recorded := prior.Services[id]
				if prior.Profile != spec.Profile || recorded.Resource == "" || !recorded.matches(before) || !recorded.Managed {
					sc.Blocked = append(sc.Blocked, id+" 未核实该资源归本项目管理")
				}
				j.Action = "stop"
			}
		case before.State == "absent":
			j.Action = "start"
		case rebuild || in.Action == "switch" && s.Launch == "watch" && !watchMatches(before, s, spec.Run):
			j.Action = "deploy"
		case before.State == "healthy" && j.Revision == before.Revision && !slices.Contains(in.Restart, id):
		case s.Update == "hot_reload" && !slices.Contains(in.Restart, id):
			j.Action = "reload"
		default:
			j.Action = "deploy"
		}
		if j.Action != "reuse" {
			if s.Launch == "combined" && in.keepVersion() {
				sc.Blocked = append(sc.Blocked, id+" 启动包含构建，无法执行原版重启")
			}
			if before.Occupied {
				sc.Blocked = append(sc.Blocked, id+" 目标正被占用")
			}
			if len(s.Actions[j.Action]) == 0 {
				sc.Blocked = append(sc.Blocked, id+" 缺少 "+j.Action+" 脚本")
			}
			if j.Action != "stop" && s.Update == "build_and_restart" {
				var output buildOutput
				if e := optional(w.read(buildFile(id, j.outputKey()), &output)); e != nil {
					return sc, nil, e
				}
				if !rebuild && w.checkOutput(output) == nil {
					j.Output = &output
				} else if in.keepVersion() {
					sc.Blocked = append(sc.Blocked, id+" 原产物缺失或校验失败，请明确更新或重新构建")
				} else {
					j.Build = true
					if len(s.Actions["build"]) == 0 {
						sc.Blocked = append(sc.Blocked, id+" 缺少构建脚本")
					}
				}
			}
			if env.Shared && !slices.Contains(sc.Shared, b.Host) {
				sc.Shared = append(sc.Shared, b.Host)
			}
			if (env.Shared || env.Kind == "test" || !a.Automatic || in.Stop || len(in.Restart) > 0) && !slices.Contains(sc.Prompts, b.Host) {
				sc.Prompts = append(sc.Prompts, b.Host)
			}
		}
		sc.Jobs[id] = j
	}
	if in.Stop {
		slices.Reverse(sc.Order)
	}
	slices.Sort(sc.Shared)
	slices.Sort(sc.Prompts)
	return sc, v, nil
}
func planOperations(w *workspace, in opsPlanArgs) (any, error) {
	if e := w.executorFor(in); e != nil {
		return nil, e
	}
	if in.Request != "" {
		if d, err := w.existingRequest(in); err != nil || d != nil {
			return d, err
		}
	}
	if in.Targets != nil || in.Action != "" || in.Choice != "" || in.Request != "" {
		sc, e := w.planInstances(in)
		if e != nil {
			return nil, e
		}
		d := w.newDeployment(sc)
		if len(sc.Blocked) > 0 {
			d.State = "blocked"
		}
		if e = d.save(w); e != nil {
			return nil, e
		}
		if in.Request != "" {
			if e = w.save(requestFile(in.Request), requestRef{d.ID, d.Key}); e != nil {
				return nil, e
			}
		}
		return d, nil
	}
	spec, a, e := w.trusted(in.Profile)
	if e != nil {
		return nil, e
	}
	sc, _, e := w.planScope(in, spec, a)
	if e != nil {
		return nil, e
	}
	d := w.newDeployment(sc)
	if len(sc.Blocked) > 0 {
		d.State = "blocked"
	}
	return d, d.save(w)
}
func (w *workspace) newDeployment(sc scope) deployment {
	return deployment{CLI: Version, Planner: w.Actor, ID: "deploy-" + token()[:16], Created: now(), Expires: time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339Nano), State: "planned", Scope: sc, Key: fingerprint(sc), Results: map[string]string{}}
}
