package dm

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
)

const cacheRoot = meta + "/cache"
const cacheFile = "local/caches.yaml"

// An index is a set of reviewed boundaries, not a list of files to erase.
// Absent in old workspaces. No implicit adoption by basename or age.
type cacheEntry struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Scope  string `json:"scope"`
	Task   string `json:"task,omitempty" yaml:"task,omitempty"`
	Repo   string `json:"repo,omitempty" yaml:"repo,omitempty"`
	Module string `json:"module,omitempty" yaml:"module,omitempty"`
	Kind   string `json:"kind"`
	Key    string `json:"key,omitempty" yaml:"key,omitempty"`
	Env    string `json:"env,omitempty" yaml:"env,omitempty"`
}
type cacheIndex map[string]cacheEntry
type cacheRegistration struct {
	Entries []cacheEntry `json:"entries"`
	Forget  []string     `json:"forget"`
	Plan    string       `json:"plan"`
	Confirm bool         `json:"confirm"`
}

func cacheOverlap(a, b string) bool {
	return overlapUse(resourceUse{Kind: "path", Key: a}, resourceUse{Kind: "path", Key: b})
}

func cacheLocation(rel string) bool {
	if !strings.HasPrefix(rel, cacheRoot+"/") || strings.ContainsAny(rel, "\\~") {
		return false
	}
	for _, p := range strings.Split(strings.TrimPrefix(rel, cacheRoot+"/"), "/") {
		if !portable(p) || strings.HasPrefix(strings.ToLower(p), ".dm-") || cacheProtected(p) {
			return false
		}
	}
	return true
}

func (c cacheEntry) valid() bool {
	if valid(c.ID) != nil || !cacheLocation(c.Path) || safeObject(c) != nil ||
		c.Repo != "" && valid(c.Repo) != nil || c.Module != "" && valid(c.Module) != nil ||
		!slices.Contains([]string{"task", "shared", "orphan"}, c.Scope) ||
		!slices.Contains([]string{"temporary", "incremental", "build", "dependency", "location", "group"}, c.Kind) ||
		(c.Kind == "group" && (c.Scope != "task" || c.Key != "")) ||
		(c.Kind == "location" && (c.Scope != "task" || c.Key == "")) ||
		(c.Scope == "task" && valid(c.Task) != nil) || (c.Scope != "task" && c.Task != "") ||
		(c.Key != "" && valid(c.Key) != nil) || (c.Env != "" && c.Key == "") ||
		!slices.Contains([]string{"", "CARGO_TARGET_DIR", "GOCACHE", "GOMODCACHE", "CCACHE_DIR", "SCCACHE_DIR", "PIP_CACHE_DIR", "UV_CACHE_DIR", "NUGET_PACKAGES", "YARN_CACHE_FOLDER", "npm_config_cache", "pnpm_config_store_dir", "GRADLE_RO_DEP_CACHE", "ZIG_LOCAL_CACHE_DIR"}, c.Env) {
		return false
	}
	// These locations are shared by the default environment or contain a mix
	// of multiple writers. They may be inspected, never retired as a unit.
	sub := strings.ToLower(strings.TrimPrefix(c.Path, cacheRoot+"/"))
	return c.Scope == "shared" || !(slices.Contains([]string{"tmp", "tmp/instances", "downloads", "packages", "packages/cargo", "packages/cargo/target", "xdg", "c"}, sub) ||
		strings.HasPrefix(sub, "c/") || strings.HasPrefix(sub, "xdg/") || strings.HasPrefix(sub, "tmp/instances/") ||
		strings.HasPrefix(sub, "packages/") && !strings.HasPrefix(sub, "packages/cargo/target/") && !strings.HasPrefix(sub, "packages/custom/"))
}

func (book cacheIndex) validate() error {
	paths := map[string]cacheEntry{}
	for id, c := range book {
		if c.ID != id || !c.valid() {
			return errors.New("缓存登记无效，请核对用途、归属、专属目录和环境变量")
		}
		key := strings.ToLower(c.Path)
		if _, exists := paths[key]; exists {
			return errors.New("缓存登记路径重复")
		}
		paths[key] = c
	}
	// A mixed build root can be bound for reuse, with separately reviewed,
	// non-writable cleanup entries below it. Never lease overlapping writers.
	for key, c := range paths {
		for p := path.Dir(key); p != cacheRoot; p = path.Dir(p) {
			if parent, ok := paths[p]; ok && (parent.Kind != "location" || parent.Task != c.Task || c.Key != "") {
				return errors.New("缓存目录相互包含，仅允许在本任务复用入口内登记独立回收项")
			}
		}
	}
	return nil
}
func (w *workspace) cacheBook() (cacheIndex, error) {
	m := cacheIndex{}
	if err := optional(w.read(cacheFile, &m)); err != nil || m == nil {
		return nil, errors.New("缓存索引损坏或不可读，保留现场")
	}
	return m, m.validate()
}

func (w *workspace) cacheOwner(c cacheEntry) error {
	if w.require("primary", "operations") == nil {
		return nil
	}
	if c.Scope == "task" && w.dev(w.Actor, c.Task) == nil {
		return nil
	}
	return errors.New("请由主会话、运维或该任务的开发会话处理")
}

func registerCache(w *workspace, a cacheRegistration) (any, error) {
	if len(a.Entries)+len(a.Forget) == 0 || (len(a.Entries) > 0 && len(a.Forget) > 0) {
		return nil, errors.New("请选择一批登记项或仅解除登记")
	}
	book, e := w.cacheBook()
	if e != nil {
		return nil, e
	}
	before := fingerprint(book)
	present := map[string]bool{}
	for _, id := range a.Forget {
		c, ok := book[id]
		if !ok || w.cacheOwner(c) != nil {
			return nil, errors.New("解除登记需核对 ID 和归属")
		}
		delete(book, id)
	}
	for _, c := range a.Entries {
		old, exists := book[c.ID]
		// Explicitly partition an existing, unbound task leaf in place.
		// A group can never be selected for whole-directory deletion.
		updated := old
		if old.Repo == "" {
			updated.Repo = c.Repo
		}
		if old.Module == "" {
			updated.Module = c.Module
		}
		if c.Kind == "group" && slices.Contains([]string{"build", "incremental", "temporary"}, old.Kind) {
			updated.Kind = "group"
		}
		if !c.valid() || w.cacheOwner(c) != nil || exists && updated != c {
			return nil, errors.New("缓存 ID 已占用或登记范围、职责不匹配")
		}
		if c.Scope == "task" {
			if _, e = w.task(c.Task); e != nil {
				return nil, e
			}
		}
		path, err := w.path(c.Path)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if (err != nil && !os.IsNotExist(err)) || (err == nil && !info.IsDir()) || (c.Scope == "orphan" && err != nil) {
			return nil, errors.New("请选择普通目录，历史遗留项必须存在")
		}
		present[c.ID] = err == nil
		book[c.ID] = c
	}
	if e = book.validate(); e != nil {
		return nil, e
	}
	plan := fingerprint([]any{"cache register", w.Root, w.Actor, before, book, present})
	out := Object{"plan": plan, "entries": a.Entries, "existing": present, "forget": a.Forget}
	if !a.Confirm {
		return out, nil
	}
	if a.Plan != plan {
		return out, errors.New("PLAN_CHANGED 缓存登记范围已变化")
	}
	if e = w.cacheIdle(); e != nil {
		return out, e
	}
	return out, w.save(cacheFile, book)
}

// Optional overlay. In particular never set CARGO_HOME or change persistent
// toolchain, authentication or system-wide settings.
func (w *workspace) bindCache(a envArgs, taskID string, env map[string]string) error {
	if a.Cache == "" && a.CacheKey == "" {
		return nil
	}
	if e := w.cacheReady(); e != nil {
		return e
	}
	book, e := w.cacheBook()
	if e != nil {
		return e
	}
	c, ok := book[a.Cache]
	if !ok || c.Scope == "orphan" || c.Key == "" || c.Key != a.CacheKey {
		return errors.New("缓存未登记或兼容条件不符，请改用其他目录")
	}
	if c.Scope == "task" {
		t, err := w.task(c.Task)
		if err != nil || !openTask(t) || w.cacheOwner(c) != nil || taskID != "" && taskID != c.Task {
			return errors.New("任务已结束或缓存属于其他任务")
		}
	}
	path, e := w.path(c.Path)
	if e != nil {
		return e
	}
	if info, err := os.Lstat(path); !os.IsNotExist(err) && (err != nil || !info.IsDir()) {
		return fmt.Errorf("缓存 %s 不是可用目录", c.ID)
	}
	env["DEV_MGMT_CACHE_PATH"] = path
	env["DEV_MGMT_CACHE_KEY"] = c.Key
	if c.Env != "" {
		env[c.Env] = path
	}
	return nil
}

// Only invoked during task lifecycle operations, never in a per-turn hook.
func (w *workspace) cacheHint(ids ...string) any {
	book, e := w.cacheBook()
	if e != nil {
		return Object{"review": true}
	}
	var rows []cacheEntry
	books := map[string]buildUsage{}
	for _, taskID := range ids {
		if _, seen := books[taskID]; seen {
			continue
		}
		if e = w.expandGroups(book, taskID); e != nil {
			return Object{"review": true}
		}
		if books[taskID], e = w.buildBook(taskID); e != nil {
			return Object{"review": true}
		}
	}
	for _, id := range keys(book) {
		c := book[id]
		if c.Scope == "task" && c.Kind != "location" && c.Kind != "group" && c.Kind != "dependency" && slices.Contains(ids, c.Task) {
			path, err := w.path(c.Path)
			if err == nil && exists(path) && books[c.Task].finishCandidate(c, path) {
				rows = append(rows, c)
			}
		}
	}
	return rows
}
