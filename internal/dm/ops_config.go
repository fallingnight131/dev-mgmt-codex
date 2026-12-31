package dm

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type commands map[string][]string
type service struct {
	Recipe        string              `json:"recipe,omitempty" yaml:"recipe,omitempty"`
	Resolved      *buildRecipe        `json:"resolved_recipe,omitempty" yaml:"-"`
	Launch        string              `json:"launch,omitempty" yaml:"launch,omitempty"`
	RuntimeInputs map[string]string   `json:"runtime_inputs,omitempty" yaml:"runtime_inputs,omitempty"`
	Persistent    bool                `json:"persistent,omitempty" yaml:"persistent,omitempty"`
	Structure     map[string][]string `json:"structure_files,omitempty" yaml:"structure_files,omitempty"`
	Build         []string            `json:"build_inputs" yaml:"build_inputs"`
	Paths         map[string][]string `json:"paths"`
	Deps          []string            `json:"runtime_dependencies" yaml:"runtime_dependencies"`
	BuildDeps     []string            `json:"build_dependencies" yaml:"build_dependencies"`
	Update        string              `json:"update"`
	Inputs        map[string]string   `json:"inputs"`
	Actions       commands            `json:"actions"`
	Timeout       int                 `json:"timeout"`
}
type environment struct {
	Kind    string   `json:"kind"`
	Address string   `json:"address"`
	Shared  bool     `json:"shared"`
	Lease   commands `json:"lease"`
}
type placement struct {
	Runtime    string        `json:"runtime,omitempty" yaml:"runtime,omitempty"`
	Host       string        `json:"host"`
	Source     string        `json:"source"`
	Port       int           `json:"port"`
	Connection string        `json:"connection"`
	Credential string        `json:"credential"`
	PortEnd    int           `json:"port_end,omitempty" yaml:"port_end,omitempty"`
	Resources  []resourceUse `json:"resources,omitempty" yaml:"resources"`
}
type profileSettings struct {
	Mode     string               `json:"mode,omitempty" yaml:"mode,omitempty"`
	Database string               `json:"database,omitempty" yaml:"database,omitempty"`
	Services map[string]placement `json:"services"`
}

type opsSpec struct {
	Mode     string `json:"mode,omitempty" yaml:"mode,omitempty"`
	Database string `json:"database,omitempty" yaml:"database,omitempty"`

	Run         *instanceRun           `json:"-"`
	Profile     string                 `json:"profile"`
	Hash        string                 `json:"hash"`
	Order       []string               `json:"order"`
	Services    map[string]service     `json:"services"`
	Placements  map[string]placement   `json:"placements"`
	Hosts       map[string]environment `json:"hosts"`
	Scripts     map[string]string      `json:"scripts"`
	Connections string                 `json:"connections_hash"`
}
type opsArgs struct {
	Profile   string `json:"profile"`
	Hash      string `json:"hash"`
	Confirm   bool   `json:"confirm"`
	Automatic bool   `json:"automatic"`
}
type trust struct {
	Parts     map[string]string `json:"-" yaml:"parts,omitempty"`
	Hash      string            `json:"hash"`
	At        string            `json:"at"`
	By        string            `json:"by"`
	Automatic bool              `json:"automatic"`
}

func (w *workspace) spec(name string) (opsSpec, error) {
	if name == "" {
		name = w.Config.Operations.Default
	}
	x := opsSpec{Profile: name, Services: map[string]service{}, Hosts: map[string]environment{}, Scripts: map[string]string{}}
	if e := valid(name); e != nil {
		return x, e
	}
	var mode profileSettings
	var catalog struct{ Services map[string]service }
	var hosts struct{ Environments map[string]environment }
	if e := w.read("operations/profiles/"+name+".yaml", &mode); e != nil {
		return x, e
	}
	if e := w.read("services.yaml", &catalog); e != nil {
		return x, e
	}
	if e := w.read("environments.yaml", &hosts); e != nil {
		return x, e
	}
	x.Placements = mode.Services
	if _, e := w.bindRuntimes(name, x.Placements); e != nil {
		return x, e
	}
	// Keep old trust receipts usable for stop/reconciliation until a
	// managed service has a declared runtime. New adapters receive both
	// profile labels separately from their host and connection reference.
	for _, b := range x.Placements {
		if b.Runtime != "" {
			if mode.Database != "" && valid(mode.Database) != nil || mode.Mode != "" && valid(mode.Mode) != nil {
				return x, errors.New("数据库和运行模式仅填写脱敏标识")
			}
			x.Mode, x.Database = mode.Mode, mode.Database
			break
		}
	}
	p, e := w.db("local", "connections.yaml")
	if e != nil {
		return x, e
	}
	x.Connections, e = sumFile(p)
	if e != nil {
		return x, e
	}
	validate := func(items commands, allowed []string) error {
		for action, argv := range items {
			if !slices.Contains(allowed, action) || len(argv) == 0 || strings.HasPrefix(argv[0], "-") {
				return errors.New("请核对已注册的脚本名与动作")
			}
			if _, ok := x.Scripts[argv[0]]; ok {
				continue
			}
			file, e := w.db("operations", "scripts", argv[0])
			if e != nil {
				return e
			}
			if ext := strings.ToLower(filepath.Ext(file)); ext == ".ps1" || ext == ".sh" {
				if e = inspectContent(file); e != nil {
					return e
				}
			}
			hash, e := sumFile(file)
			if e != nil {
				return e
			}
			x.Scripts[argv[0]] = hash
		}
		return nil
	}
	visited := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if visited[id] == 1 {
			return errors.New("服务依赖存在环 " + id)
		}
		if visited[id] == 2 {
			return nil
		}
		visited[id] = 1
		s, ok := catalog.Services[id]
		if !ok {
			return errors.New("未登记服务 " + id)
		}
		binding, ok := mode.Services[id]
		if !ok {
			return errors.New("运行方案遗漏服务 " + id)
		}
		if e := valid(id, binding.Host); e != nil {
			return e
		}
		env, ok := hosts.Environments[binding.Host]
		if !ok || !slices.Contains([]string{"local", "private", "shared", "test"}, env.Kind) {
			return errors.New("未明确环境归属或目标未开放部署")
		}
		if env.Kind == "shared" {
			env.Shared = true
		}
		if env.Kind != "local" && env.Address == "" {
			return errors.New("需要登记实际目标地址")
		}
		if binding.Port < 0 || binding.Port > 65535 || !slices.Contains([]string{"preview", "existing", "workspace"}, binding.Source) {
			return errors.New("服务来源或端口不合法")
		}
		if e := validatePlacement(binding, env); e != nil {
			return fmt.Errorf("%s: %w", id, e)
		}
		if s.Update == "" && binding.Source == "existing" {
			s.Update = "reuse"
		}
		if !slices.Contains([]string{"reuse", "hot_reload", "restart", "build_and_restart"}, s.Update) {
			return errors.New("未知服务更新方式")
		}
		if (s.Update == "reuse") != (binding.Source == "existing") || s.Update != "reuse" && len(s.Build) == 0 {
			return errors.New("已有服务只允许复用，预览服务需明确构建输入")
		}
		if s.Timeout < 0 || s.Timeout > 7200 {
			return errors.New("脚本超时范围为 1 至 7200 秒")
		}
		if e := validate(s.Actions, []string{"probe", "build", "start", "deploy", "reload", "stop", "rollback"}); e != nil {
			return e
		}
		if e := validate(env.Lease, []string{"acquire", "release", "pin", "unpin"}); e != nil {
			return e
		}
		if len(s.Actions["probe"]) == 0 {
			return fmt.Errorf("服务 %s 缺少版本及健康检查入口", id)
		}
		if env.Shared && s.Update != "reuse" {
			for _, k := range []string{"acquire", "release", "pin", "unpin"} {
				if len(env.Lease[k]) == 0 {
					return errors.New("共享目标需要统一的占用检查与更新锁脚本")
				}
			}
		}
		for key := range s.Paths {
			if !slices.Contains(s.Build, key) {
				return errors.New("路径应对应已登记构建输入")
			}
		}
		if !slices.Contains([]string{"", "source", "watch", "artifact", "combined"}, s.Launch) ||
			s.Launch == "artifact" && s.Update != "build_and_restart" ||
			s.Launch == "watch" && (s.Update != "hot_reload" || env.Kind != "local" || env.Shared) {
			return fmt.Errorf("服务 %s 启动能力与运行方式不匹配", id)
		}
		if e := validateStructure(s); e != nil {
			return e
		}
		if s.Recipe != "" {
			r, err := w.recipe(s.Recipe)
			if err != nil {
				return err
			}
			if len(s.Actions["build"]) == 0 || !slices.Contains(s.Build, r.Repo) || r.ReportGroup != "" {
				return errors.New("服务编译方案需要对应的构建仓库和构建动作")
			}
			s.Resolved = &r
			// Services with scoped inputs must include the recipe's lock
			// files and scripts. Otherwise the full tree is already covered.
			if len(s.Paths[r.Repo]) > 0 {
				for _, file := range r.Inputs {
					s.Paths[r.Repo] = append(s.Paths[r.Repo], filepath.ToSlash(filepath.Join(r.Cwd, file)))
				}
			}
		}
		x.Services[id] = s
		x.Hosts[binding.Host] = env
		for _, dep := range append(slices.Clone(s.Deps), s.BuildDeps...) {
			if e := visit(dep); e != nil {
				return e
			}
		}
		visited[id] = 2
		x.Order = append(x.Order, id)
		return nil
	}
	for _, id := range keys(mode.Services) {
		if e = visit(id); e != nil {
			return x, e
		}
	}
	if e = safeObject(x); e != nil {
		return x, e
	}
	x.Hash = fingerprint(x)
	return x, nil
}
func inspectOps(w *workspace, in opsArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	x, e := w.spec(in.Profile)
	if e != nil {
		return nil, e
	}
	return struct {
		opsSpec
		Review profileReview `json:"review"`
	}{x, w.reviewProfile(x)}, nil
}
func trustOps(w *workspace, in opsArgs) (any, error) {
	if e := w.require("primary", "operations"); e != nil {
		return nil, e
	}
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	x, e := w.spec(in.Profile)
	if e != nil {
		return nil, e
	}
	if x.Hash != in.Hash {
		return nil, errors.New("脚本、目标或方案已变更，请先审查 ops inspect")
	}
	a := trust{Hash: x.Hash, At: now(), By: w.Actor, Automatic: in.Automatic, Parts: x.parts()}
	return a, w.save("local/trust/"+x.Profile+".yaml", a)
}
func (w *workspace) trusted(name string) (opsSpec, trust, error) {
	x, e := w.spec(name)
	if e != nil {
		return x, trust{}, e
	}
	var a trust
	if len(x.Services) > 0 {
		if e = w.read("local/trust/"+x.Profile+".yaml", &a); e != nil || a.Hash != x.Hash {
			return x, a, errors.New("NEEDS_REVIEW 请核对配置与脚本，再执行 ops trust")
		}
	}
	return x, a, nil
}
