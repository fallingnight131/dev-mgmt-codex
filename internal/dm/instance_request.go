package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Each target is independently addressable. Its source items are combined
// within that target, never across targets in the same request.
type sourceItem struct {
	Task     string `json:"task,omitempty" yaml:"task,omitempty"`
	Repo     string `json:"repo,omitempty" yaml:"repo,omitempty"`
	Baseline bool   `json:"baseline,omitempty" yaml:"baseline,omitempty"`
}
type runSource struct {
	Kind    string       `json:"kind"`
	Items   []sourceItem `json:"items,omitempty" yaml:"items,omitempty"`
	Content string       `json:"content,omitempty" yaml:"content,omitempty"`
	Version string       `json:"version,omitempty" yaml:"version,omitempty"`
}
type runTarget struct {
	FilesOnly []string  `json:"files_only,omitempty" yaml:"files_only,omitempty"`
	ID        string    `json:"instance_id,omitempty" yaml:"instance_id,omitempty"`
	Name      string    `json:"name,omitempty" yaml:"name,omitempty"`
	Profile   string    `json:"profile,omitempty" yaml:"profile,omitempty"`
	Source    runSource `json:"source"`
	Services  []string  `json:"services,omitempty" yaml:"services,omitempty"`
	Fixed     bool      `json:"fixed,omitempty" yaml:"fixed,omitempty"`
	Watch     bool      `json:"watch,omitempty" yaml:"watch,omitempty"`
}
type instanceRun struct {
	// Only used during planning. Never trust a persisted list of dirty files.
	working     map[string]map[string]string
	Target      runTarget         `json:"target"`
	Code        version           `json:"code"`
	Direct      map[string]string `json:"direct,omitempty" yaml:"direct,omitempty"`
	Directories map[string]string `json:"directories"`
	Ports       map[string]int    `json:"ports"`
	Claims      []resourceUse     `json:"resources,omitempty" yaml:"resources,omitempty"`
}

const instancesFile = "state/operations/instances.yaml"

type instances map[string]runtimeStatus

func validInstanceID(id string) bool {
	return id != "legacy" && len(id) <= 64 && strings.ToLower(id) == id && valid(id) == nil
}

// Validate every path before it can reach a script, including after a crash.
// Checking Git state separately lets a stopped instance outlive a closed task.
func validRun(r *instanceRun) bool {
	if r == nil || !validInstanceID(r.Target.ID) || valid(r.Target.Profile) != nil || len(r.Directories) == 0 || len(r.Direct) > len(r.Directories) {
		return false
	}
	v := r.Code
	key := "preview-" + fingerprint(v.Input)[:24]
	if len(r.Direct) == len(r.Directories) {
		key = "live-" + fingerprint([]any{v.Input, r.Direct})[:24]
	}
	if key != v.ID || (len(r.Direct) > 0) != (v.Input.Branch == "instance-live") {
		return false
	}
	for repo, dir := range r.Directories {
		if valid(repo) != nil || !objectID(v.Heads[repo]) {
			return false
		}
		expected := "worktrees/integration/" + r.Target.ID + "/" + repo
		if stamp, ok := r.Direct[repo]; ok {
			if len(stamp) != 64 {
				return false
			}
			expected = ""
			for _, item := range v.Input.Tasks {
				if _, exists := item.Repos[repo]; exists {
					if expected != "" || valid(item.ID) != nil {
						return false
					}
					expected = "worktrees/tasks/" + item.ID + "/" + repo
				}
			}
		}
		if expected == "" || expected != dir {
			return false
		}
	}
	for repo := range r.Direct {
		if r.Directories[repo] == "" {
			return false
		}
	}
	for n, port := range r.Ports {
		if valid(n) != nil || port < 1 || port > 65535 {
			return false
		}
	}
	return true
}

func (w *workspace) instances() (instances, error) {
	m := instances{}
	if e := optional(w.read(instancesFile, &m)); e != nil {
		return nil, e
	}
	for id, r := range m {
		if !validRun(r.Run) || r.Run.Target.ID != id || r.Profile != r.Run.Target.Profile || r.Version != "" && r.Version != r.Run.Code.ID || safeObject(r) != nil {
			return nil, errors.New("实例登记异常，请核对运行记录")
		}
	}
	if m == nil {
		return nil, errors.New("实例索引为空，请核对")
	}
	return m, nil
}

var errRuntimeInUse = errors.New("运行资源占用")

func (w *workspace) checkInstanceTask(taskID, repo string) error {
	// Historic selections are inert. A live legacy endpoint still owns its version.
	old, e := w.liveRecord(nil)
	if e != nil {
		return e
	}
	if old.Version != "" {
		var prior version
		if valid(old.Version) != nil || w.read("state/previews/"+old.Version+".yaml", &prior) != nil || prior.ID != old.Version {
			return errors.New("实际运行版本异常")
		}
		if _, ok := prior.Input.find(taskID); ok {
			return fmt.Errorf("%w: 运行服务仍在使用任务版本", errRuntimeInUse)
		}
	}
	live, e := w.instances()
	if e != nil {
		return e
	}
	uses := func(r *instanceRun) bool {
		x, ok := r.Code.Input.find(taskID)
		if repo == "" {
			return ok
		}
		_, has := x.Repos[repo]
		return has
	}
	for _, id := range keys(live) {
		if r := live[id]; r.Version != "" && uses(r.Run) {
			return fmt.Errorf("%w: 运行实例 %s 仍依赖此任务", errRuntimeInUse, id)
		}
	}
	pending, e := w.instanceOperations(true)
	if e != nil {
		return e
	}
	for _, id := range keys(pending) {
		sc := pending[id].Scope
		units := sc.Units
		if sc.Run != nil {
			units = []scope{sc}
		}
		for _, u := range units {
			if u.Run == nil || uses(u.Run) {
				return fmt.Errorf("%w: 运行计划 %s 仍待处理", errRuntimeInUse, id)
			}
		}
	}
	return nil
}

func activeTask(t task) bool {
	return len(t.Repos) > 0 && !slices.Contains([]string{"pending", "creating", "paused", "closing", "closed"}, t.State)
}

type runOption struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	State       string            `json:"state"`
	Branches    map[string]string `json:"branches"`
	Unavailable []string          `json:"unavailable,omitempty"`
}
type profileChoice struct {
	RuntimeState string            `json:"runtime_state"`
	Selected     map[string]string `json:"selected,omitempty"`
	Missing      []string          `json:"missing,omitempty"`
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Aliases      []string          `json:"aliases"`
	Mode         string            `json:"mode,omitempty" yaml:"mode,omitempty"`
	Database     string            `json:"database,omitempty" yaml:"database,omitempty"`

	Services map[string]placement `json:"services"`
}
type runChoices struct {
	Reuse     map[string]reuseAdvice `json:"reuse,omitempty"`
	State     string                 `json:"state"`
	Choice    string                 `json:"choice"`
	Profiles  []profileChoice        `json:"profiles"`
	Tasks     []runOption            `json:"tasks"`
	Default   string                 `json:"default_profile"`
	Current   instances              `json:"instances"`
	Questions []string               `json:"questions"`
	Targets   []runTarget            `json:"targets,omitempty"`
}

// Read only registration metadata. No snapshots, execution of project scripts
// or changes to the worktrees while the user is still choosing.
func (w *workspace) choices() (runChoices, error) {
	c := runChoices{Default: w.Config.Operations.Default, State: "ready"}
	var e error
	c.Current, e = w.instances()
	if e != nil {
		return c, e
	}
	list, e := w.tasks()
	if e != nil {
		return c, e
	}
	for _, t := range list {
		if t.State == "closed" || len(t.Repos) == 0 {
			continue
		}
		item := runOption{ID: t.ID, Title: t.Title, State: t.State, Branches: map[string]string{}}
		for _, id := range keys(t.Repos) {
			r := t.Repos[id]
			item.Branches[id] = r.Branch
			if !activeTask(t) || r.Parked != "" || r.Retired {
				item.Unavailable = append(item.Unavailable, id)
			} else if p, err := w.path(r.Worktree); err != nil || !exists(p) {
				item.Unavailable = append(item.Unavailable, id)
			}
		}
		c.Tasks = append(c.Tasks, item)
	}
	files, e := w.rotationEntries("operations/profiles")
	if e != nil {
		return c, e
	}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".yaml")
		if !ok || valid(id) != nil {
			continue
		}
		var p profileChoice
		if e = w.read("operations/profiles/"+f.Name(), &p); e != nil {
			return c, e
		}
		p.ID = id
		saved, err := w.bindRuntimes(id, p.Services)
		if err != nil {
			return c, err
		}
		p.Selected = saved.Services
		p.RuntimeState = "configured"
		if len(p.Services) == 0 {
			p.RuntimeState = "setup_required"
		}
		for _, name := range keys(p.Services) {
			b := p.Services[name]
			if b.Source == "preview" || b.Source != "existing" && b.Runtime == "" {
				p.Missing = append(p.Missing, name)
				p.RuntimeState = "needs_choice"
			}
		}
		c.Profiles = append(c.Profiles, p)
	}
	if e = safeObject(c); e != nil {
		return c, e
	}
	c.Choice = fingerprint(c)
	return c, nil
}

func resolveOperations(w *workspace, a opsPlanArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	c, e := w.choices()
	if e != nil {
		return nil, e
	}
	a = a.resumeCandidate(c.Current)
	if len(a.Targets) == 0 {
		for _, p := range c.Profiles {
			if p.RuntimeState != "configured" {
				c.Questions = append(c.Questions, p.ID+" 需 ops discover 核实服务与运行方式，禁止直接调用旧脚本")
			}
		}
		c.Questions = append(c.Questions, "选择单个工作树、多个实例分别运行、组合运行、全部集成或已有实例")
	} else {
		for _, t := range a.Targets {
			if t.Source.Kind == "" && t.ID == "" {
				c.Questions = append(c.Questions, "请指定代码来源或已有实例")
			}
			if t.Profile == "" && t.Source.Kind != "" && len(c.Profiles) > 1 {
				c.Questions = append(c.Questions, "请确认运行方案、位置与数据库")
			}
		}
	}
	if len(c.Questions) > 0 {
		c.State = "needs_choice"
	} else {
		c.Targets, e = w.resolveTargets(a, c.Current)
		if e == nil {
			c.Reuse = map[string]reuseAdvice{}
			for index, t := range c.Targets {
				if c.Reuse[t.ID], e = w.resolveSource(t, a.Action, c.Current); e != nil {
					break
				}
				if a.Targets[index].Source.Kind == "" {
					c.Targets[index] = runTarget{ID: t.ID}
				}
			}
		}
		if e != nil {
			c.State = "blocked"
			if strings.Contains(e.Error(), "RUNTIME_CHOICE_REQUIRED") {
				c.State = "needs_choice"
			}
			c.Questions = []string{e.Error()}
		}
	}
	return c, nil
}

func (w *workspace) resolveSource(t runTarget, action string, live instances) (reuseAdvice, error) {
	s, e := w.spec(t.Profile)
	if e != nil {
		return reuseAdvice{}, e
	}
	review := w.reviewProfile(s)
	need, e := s.inputsFor(t)
	if e != nil {
		return reuseAdvice{}, e
	}
	if action != "stop" {
		if err := s.requireRuntimes(); err != nil {
			return reuseAdvice{}, err
		}
	}
	if len(need) == 0 {
		return reuseAdvice{}, errors.New("SETUP_REQUIRED 没有服务，请先 ops discover 并适配脚本，禁止自行启动")
	}
	var structure map[string]string
	switch {
	case action == "stop" || action == "restart":
	case t.Source.Kind == "saved":
		if _, e = w.savedSource(t.Source, need); e != nil {
			return reuseAdvice{}, e
		}
	default:
		sel, _, e := w.expandInputs(t.Source, need)
		if e != nil {
			return reuseAdvice{}, e
		}
		dirs := map[string]string{}
		for _, repo := range keys(sel) {
			for _, item := range sel[repo] {
				if _, e = w.checkout(item, repo, false); e != nil {
					return reuseAdvice{}, e
				}
			}
			if len(sel[repo]) == 1 {
				dirs[repo] = sel[repo][0].Repos[repo].Worktree
			}
		}
		if t.Source.Content == "working" && !t.Fixed && !s.needsBuild() && len(dirs) == len(need) {
			structure, e = w.structure(s, &instanceRun{Direct: dirs, Directories: dirs})
			if e != nil {
				return reuseAdvice{}, e
			}
		}
	}
	return adviseReuse(s, t, live, structure, review), nil
}

func (w *workspace) resolveTargets(a opsPlanArgs, live instances) ([]runTarget, error) {
	a = a.resumeCandidate(live)
	if len(a.Targets) == 0 || !slices.Contains([]string{"", "start", "restore", "stop", "restart", "update", "rebuild", "switch"}, a.Action) || a.Profile != "" || a.Stop || len(a.Restart) > 0 || a.Request != "" && valid(a.Request) != nil || safeObject(a) != nil {
		return nil, errors.New("请明确指定实例列表、动作及脱敏方案，勿与旧版全局参数混用")
	}
	if a.Choice != "" {
		c, e := w.choices()
		if e != nil {
			return nil, e
		}
		if c.Choice != a.Choice {
			return nil, errors.New("PLAN_CHANGED 备选任务、实例或方案已变化，请重新 ops resolve")
		}
	}
	seen := map[string]bool{}
	var targets []runTarget
	for _, t := range a.Targets {
		old := live[t.ID]
		if a.Action == "switch" && (old.Version == "" || t.Source.Kind == "") {
			return nil, errors.New("切换需明确原实例及新代码来源")
		}
		if a.Action == "stop" || a.Action == "restart" || a.Action == "restore" || a.Action == "update" || t.Source.Kind == "" {
			if old.Run == nil || old.Version == "" || fingerprint(t) != fingerprint(runTarget{ID: t.ID}) {
				return nil, errors.New("操作已有实例时仅填写正在运行的 instance_id")
			}
			t = old.Run.Target
		} else {
			if t.Profile == "" {
				t.Profile = w.Config.Operations.Default
			}
			if t.Source.Kind == "all" {
				if len(t.Source.Items) > 0 {
					return nil, errors.New("全部集成不能混用任务清单")
				}
				tasks, e := w.tasks()
				if e != nil {
					return nil, e
				}
				for _, x := range tasks {
					if activeTask(x) {
						t.Source.Items = append(t.Source.Items, sourceItem{Task: x.ID})
					}
				}
				t.Source.Kind = "worktrees"
			}
			if t.Source.Kind == "worktrees" && t.Source.Content == "" {
				t.Source.Content = "working"
				if !w.Config.Preview.Uncommitted {
					t.Source.Content = "head"
				}
			}
			if len(t.FilesOnly) > 0 {
				t.Fixed = true
			}
			if t.ID == "" {
				t.ID = "run-" + fingerprint(t)[:12]
			}
			if old = live[t.ID]; a.Action != "switch" && old.Version != "" && fingerprint(t) != fingerprint(old.Run.Target) {
				return nil, fmt.Errorf("实例 %s 正在运行另一套配置，请保留或明确停止后切换", t.ID)
			}
		}
		if !validInstanceID(t.ID) || valid(t.Profile) != nil || seen[t.ID] {
			return nil, errors.New("实例 ID 无效或重复，请使用不超过 64 字节的小写标识")
		}
		seen[t.ID] = true
		targets = append(targets, t)
	}
	return targets, nil
}
