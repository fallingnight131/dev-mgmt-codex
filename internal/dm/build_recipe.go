package dm

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// Recipes are opt-in. Repository tools still own their build graphs and
// invalidation. A recipe identifies one repeatable purpose, not a source tree.
type buildRecipe struct {
	Repo        string            `json:"repo,omitempty" yaml:"repo,omitempty"`
	Module      string            `json:"module"`
	Purpose     string            `json:"purpose"`
	Target      string            `json:"target"`
	Variant     string            `json:"variant"`
	Toolchain   string            `json:"toolchain"`
	Default     bool              `json:"default,omitempty" yaml:"default,omitempty"`
	Cwd         string            `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Command     []string          `json:"command"`
	Env         map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
	Inputs      []string          `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	Covers      []string          `json:"covers,omitempty" yaml:"covers,omitempty"`
	Cache       string            `json:"cache,omitempty" yaml:"cache,omitempty"`
	CacheKey    string            `json:"cache_key,omitempty" yaml:"cache_key,omitempty"`
	Units       []string          `json:"units,omitempty" yaml:"units,omitempty"`
	Complete    bool              `json:"complete,omitempty" yaml:"complete,omitempty"`
	ReportGroup string            `json:"report_group,omitempty" yaml:"report_group,omitempty"`
}

type recipeFile struct {
	Recipes map[string]buildRecipe `json:"recipes"`
}
type localRecipes struct {
	Overrides   map[string]map[string]string `json:"overrides"`
	Preferences map[string][]string          `json:"preferences,omitempty" yaml:"preferences,omitempty"`
}

// Do not echo parser diagnostics containing a mistyped value or a credential.
func (w *workspace) buildSettings(name string, dst any) error {
	p, e := w.db(name)
	if e != nil {
		return e
	}
	st, e := os.Lstat(p)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("请检查 %s 是否为普通文件", name)
	}
	f, e := os.Open(p)
	if e != nil {
		return e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, buildFileLimit+1))
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if e != nil || len(data) > buildFileLimit || dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF || safeObject(dst) != nil {
		return fmt.Errorf("请检查 %s 的格式、字段和脱敏内容", name)
	}
	return nil
}

// Only non-sensitive scalar tuning knobs. Paths come from the registered
// cache or workspace overlay. Never accept shell startup, credential or
// executable search environment from a recipe.
func checkBuildEnv(env map[string]string) error {
	for k, v := range env {
		switch k {
		case "CARGO_INCREMENTAL", "CARGO_PROFILE_DEV_INCREMENTAL", "CARGO_PROFILE_TEST_INCREMENTAL",
			"CARGO_PROFILE_DEV_DEBUG", "CARGO_PROFILE_TEST_DEBUG", "CARGO_BUILD_JOBS", "CARGO_NET_OFFLINE",
			"RUSTUP_TOOLCHAIN", "CARGO_BUILD_TARGET", "GOOS", "GOARCH", "GOAMD64", "CGO_ENABLED", "GOMAXPROCS",
			"NODE_ENV", "NODE_NO_WARNINGS", "CI", "VITE_MODE", "PYTHONOPTIMIZE", "PYTHONDONTWRITEBYTECODE",
			"UV_OFFLINE", "PIP_NO_INDEX", "GRADLE_MAX_WORKERS", "DOTNET_CONFIGURATION", "CMAKE_BUILD_TYPE",
			"CMAKE_BUILD_PARALLEL_LEVEL", "CCACHE_MAXSIZE", "SCCACHE_CACHE_SIZE", "ZIG_TARGET":
			if valid(v) == nil {
				continue
			}
		}
		return errors.New("编译环境只接受已知的非敏感参数，路径使用缓存登记，其他设置交给项目脚本")
	}
	return nil
}

func (r buildRecipe) validate() error {
	if valid(r.Module, r.Purpose, r.Target, r.Variant, r.Toolchain) != nil || r.Repo != "" && valid(r.Repo) != nil ||
		len(r.Command) == 0 || strings.TrimSpace(r.Command[0]) == "" || strings.HasPrefix(r.Command[0], "-") ||
		(r.Cache == "" && r.CacheKey != "") || r.Cache != "" && valid(strings.ReplaceAll(r.Cache, "{task}", "1"), r.CacheKey) != nil ||
		valid(r.Covers...) != nil || checkBuildEnv(r.Env) != nil || safeObject(r) != nil {
		return errors.New("编译方案的模块、用途、平台、变体、工具链、命令或缓存声明无效")
	}
	for _, v := range r.Command {
		if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return errors.New("编译命令参数含有控制字符")
		}
	}
	if slices.Contains(r.Inputs, "") || slices.Contains(r.Inputs, ".") {
		return errors.New("编译输入应为文件")
	}
	for _, p := range append(slices.Clone(r.Inputs), r.Cwd) {
		if p != "" && (!filepath.IsLocal(p) || path.Clean(p) != p || strings.ContainsAny(p, "\\:") || strings.IndexFunc(p, unicode.IsControl) >= 0 || protected(p)) {
			return errors.New("编译工作目录和输入应为仓库内的普通相对路径")
		}
	}
	if r.ReportGroup != "" && valid(strings.ReplaceAll(r.ReportGroup, "{task}", "1")) != nil || r.Complete && r.ReportGroup == "" && r.Cache == "" && len(r.Units) == 0 {
		return errors.New("完整清单需要明确缓存或登记的子项组")
	}
	for _, id := range r.Units {
		if valid(strings.ReplaceAll(id, "{task}", "1")) != nil {
			return errors.New("编译缓存单元 ID 无效")
		}
	}
	return nil
}

func (w *workspace) recipes(local *localRecipes) (map[string]buildRecipe, error) {
	var project recipeFile
	if e := w.buildSettings("operations/builds.yaml", &project); e != nil {
		return nil, e
	}
	if e := w.buildSettings("local/builds.yaml", local); e != nil {
		return nil, e
	}
	for id, r := range project.Recipes {
		if valid(id) != nil {
			return nil, errors.New("编译方案名称无效")
		}
		if r.Env == nil {
			r.Env = map[string]string{}
		}
		maps.Copy(r.Env, local.Overrides[id])
		if e := r.validate(); e != nil {
			return nil, fmt.Errorf("%s: %w", id, e)
		}
		project.Recipes[id] = r
	}
	return project.Recipes, nil
}

func (w *workspace) recipe(id string) (buildRecipe, error) {
	entries, e := w.recipes(&localRecipes{})
	if e != nil {
		return buildRecipe{}, e
	}
	r, ok := entries[id]
	if !ok {
		return r, errors.New("未找到指定编译方案，请先核对 build inspect")
	}
	return r, nil
}

type buildQuery struct {
	Recipe   string `json:"recipe"`
	Repo     string `json:"repo"`
	Module   string `json:"module"`
	Purpose  string `json:"purpose"`
	Target   string `json:"target"`
	Task     string `json:"task"`
	Discover bool   `json:"discover"`
	Cwd      string `json:"cwd"`
}

func inspectBuild(w *workspace, q buildQuery) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	var local localRecipes
	plans, e := w.recipes(&local)
	if e != nil {
		return nil, e
	}
	options := map[string]buildRecipe{}
	var defaults, preferred []string
	variants := map[string]string{}
	overrides := map[string][]string{}
	for id, p := range plans {
		if q.Recipe != "" && id != q.Recipe || q.Repo != "" && p.Repo != q.Repo || q.Module != "" && p.Module != q.Module ||
			q.Purpose != "" && p.Purpose != q.Purpose || q.Target != "" && p.Target != q.Target {
			continue
		}
		options[id] = p
		variants[id] = fingerprint(p)
		if len(local.Overrides[id]) > 0 {
			overrides[id] = keys(local.Overrides[id])
		}
		if q.Task != "" && slices.Contains(local.Preferences[q.Task], id) {
			preferred = append(preferred, id)
		}
		if p.Default {
			defaults = append(defaults, id)
		}
	}
	out := Object{"recipes": options, "settings": variants, "local_keys": overrides}
	if len(options) == 1 {
		out["selected"] = keys(options)[0]
		out["source"] = "single"
	} else if q.Purpose != "" && q.Module != "" && sameBuildScope(options) {
		if len(preferred) == 1 {
			out["selected"], out["source"] = preferred[0], "task"
		} else if len(preferred) == 0 && len(defaults) == 1 {
			out["selected"], out["source"] = defaults[0], "project"
		}
	}
	if q.Task != "" {
		if e = w.buildOwner(q.Task); e != nil {
			return nil, e
		}
		book, e := w.buildBook(q.Task)
		if e != nil {
			return nil, e
		}
		out["history"] = book.Runs
	}
	if q.Discover {
		if out["discovered"], e = w.discoverBuild(q); e != nil {
			return nil, e
		}
	}
	return out, nil
}

func sameBuildScope(options map[string]buildRecipe) bool {
	var first *buildRecipe
	for _, p := range options {
		if first != nil && (first.Repo != p.Repo || first.Target != p.Target) {
			return false
		}
		first = &p
	}
	return true
}

func (r buildRecipe) resolve(taskID string, a *envArgs, overrides map[string]string) (buildRecipe, error) {
	if a.Cache != "" || a.CacheKey != "" {
		return r, errors.New("编译方案和直接选择缓存只能使用一种")
	}
	if e := checkBuildEnv(overrides); e != nil {
		return r, e
	}
	r.Env = maps.Clone(r.Env)
	maps.Copy(r.Env, overrides)
	if safeObject(r.Env) != nil {
		return r, errors.New("编译环境含敏感内容")
	}
	r.Units = slices.Clone(r.Units)
	for i := range r.Units {
		r.Units[i] = strings.ReplaceAll(r.Units[i], "{task}", taskID)
	}
	if taskID == "" && (strings.Contains(r.Cache, "{task}") || len(r.Units) > 0 || r.ReportGroup != "") {
		return r, errors.New("编译方案需明确任务归属")
	}
	r.Cache = strings.ReplaceAll(r.Cache, "{task}", taskID)
	r.ReportGroup = strings.ReplaceAll(r.ReportGroup, "{task}", taskID)
	a.Cache, a.CacheKey = r.Cache, r.CacheKey
	return r, nil
}

func (r buildRecipe) overlay(id string, env map[string]string) {
	maps.Copy(env, r.Env)
	env["DEV_MGMT_BUILD_RECIPE"] = id
	env["DEV_MGMT_BUILD_HASH"] = fingerprint(r)
}

// Documentation, selection hints and scheduling do not affect the artifact.
// The complete recipe still participates in operations trust and validation.
func (r buildRecipe) artifact() buildRecipe {
	r.Default, r.Complete = false, false
	r.Covers, r.Units, r.ReportGroup = nil, nil, ""
	r.Env = maps.Clone(r.Env)
	for _, k := range []string{"CARGO_BUILD_JOBS", "GOMAXPROCS", "CMAKE_BUILD_PARALLEL_LEVEL", "GRADLE_MAX_WORKERS", "CCACHE_MAXSIZE", "SCCACHE_CACHE_SIZE"} {
		delete(r.Env, k)
	}
	return r
}

// A quick source stamp is for deciding if a run can advance the usage
// record. Full verification and runnable artifact keys have stricter inputs.
func (r buildRecipe) inputs(dir string) (string, error) {
	files := map[string]string{}
	for _, name := range r.Inputs {
		file, e := within(dir, name)
		if e != nil || name == "" {
			return "", errors.New("编译输入路径无效")
		}
		h, e := checkFileHash(file, false)
		if e != nil {
			return "", e
		}
		files[name] = h
	}
	return fingerprint([]any{r, files}), nil
}
