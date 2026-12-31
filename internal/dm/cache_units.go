package dm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A group is a non-writable boundary inside a task. Its direct children
// are never authorized by their parent. Derive IDs, never accept paths.
func cacheChild(group cacheEntry, name string) cacheEntry {
	p := group.Path + "/" + name
	return cacheEntry{ID: "unit-" + fingerprint([]any{group.ID, group.Task, p})[:24], Scope: "task", Task: group.Task, Repo: group.Repo, Module: group.Module, Path: p, Kind: "unit"}
}

func (c cacheEntry) matches(task, repo, module string) bool {
	return (task == "" || c.Task == task) && (repo == "" || c.Repo == repo) && (module == "" || c.Module == module)
}

// Fast inventory describes recorded evidence only. The cleanup plan
// additionally checks occupants, directory identities and current contents.
func (b buildUsage) assess(c cacheEntry) Object {
	d, ok := b.Notes[c.ID]
	switch {
	case c.Kind == "location" || c.Kind == "group":
		return Object{"status": "boundary"}
	case d.State == "held":
		return Object{"status": "held", "evidence": d.Evidence}
	case b.referenced(c):
		return Object{"status": "current"}
	case ok:
		return Object{"status": d.State, "evidence": d.Evidence}
	default:
		return Object{"status": "unknown"}
	}
}

// A task may surrender a previously verified live unit at closure. An
// unclassified neighbour or a replacement at the same path stays protected.
func (b buildUsage) finishCandidate(c cacheEntry, path string) bool {
	if b.claims(c, false) {
		return false
	}
	if d, ok := b.Notes[c.ID]; ok {
		return (d.State == "retired" || d.State == "idle") && d.Identity != "" && d.Identity == unitIdentity(path, c)
	}
	if c.Kind != "unit" {
		return true
	}
	for _, run := range b.Runs {
		if ref, ok := run.Current[c.ID]; ok && ref.Identity != "" && ref.Identity == unitIdentity(path, c) {
			return true
		}
	}
	return false
}

func (w *workspace) expandGroups(book cacheIndex, task string) error {
	for _, id := range keys(book) {
		c := book[id]
		if c.Kind != "group" || task != "" && c.Task != task || w.cacheOwner(c) != nil {
			continue
		}
		dir, e := w.path(c.Path)
		if e != nil {
			return e
		}
		// On Windows an attempt to enumerate a regular file may look like
		// a missing directory. Verify the boundary before enumerating it.
		info, e := os.Lstat(dir)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !info.IsDir() {
			return errors.New("缓存组路径不再是普通目录，请复核原有登记")
		}
		files, e := os.ReadDir(dir)
		if e != nil {
			return e
		}
		for _, f := range files {
			item := cacheChild(c, f.Name())
			if !f.IsDir() || f.Type()&os.ModeIrregular != 0 || !cacheLocation(item.Path) || safeObject(item) != nil {
				continue
			}
			if _, exists := book[item.ID]; exists {
				return errors.New("缓存子项 ID 冲突，请核实索引")
			}
			book[item.ID] = item
		}
	}
	return nil
}

type cacheDecision struct {
	Observed string `json:"observed,omitempty" yaml:"observed,omitempty"`
	State    string `json:"state"`
	Evidence string `json:"evidence"`
	Identity string `json:"identity"`
	Stamp    string `json:"stamp,omitempty" yaml:"stamp,omitempty"`
	At       string `json:"at"`
	Cost     int64  `json:"elapsed_ms,omitempty" yaml:"elapsed_ms,omitempty"`
}

// Newer writes invalidate automatic evidence even if they only changed a
// nested file. Age alone can never turn an unknown directory into a candidate.
func (d cacheDecision) matches(dir string, c cacheEntry, scan cacheScan) bool {
	if d.Identity == "" || d.Identity != unitIdentity(dir, c) {
		return false
	}
	if d.Stamp != "" {
		return d.Stamp == scan.stamp
	}
	at, err := time.Parse(time.RFC3339Nano, d.Observed)
	return err == nil && scan.newest <= at.UnixNano()
}

type cacheReviewArgs struct {
	Task     string   `json:"task"`
	IDs      []string `json:"ids"`
	State    string   `json:"state"`
	Evidence string   `json:"evidence"`
	Plan     string   `json:"plan"`
	Confirm  bool     `json:"confirm"`
}

// Read-only until the plan is confirmed. Manual classification is useful
// for pre-upgrade caches and tools that cannot report a complete set.
// Never supersede an active usage claim with a manual decision.
func reviewCache(w *workspace, a cacheReviewArgs) (any, error) {
	if e := w.buildOwner(a.Task); e != nil {
		return nil, e
	}
	switch a.State {
	case "retired", "idle", "held", "unknown":
	default:
		return nil, errors.New("请选择 retired、idle、held 或 unknown")
	}
	if len(a.IDs) == 0 || valid(a.Evidence) != nil || safeObject(a) != nil {
		return nil, errors.New("需要具体缓存 ID 和脱敏的复核依据编号")
	}
	if e := w.cacheIdle(); e != nil {
		return nil, e
	}
	book, e := w.cacheBook()
	if e != nil {
		return nil, e
	}
	if e = w.expandGroups(book, a.Task); e != nil {
		return nil, e
	}
	usage, e := w.buildBook(a.Task)
	if e != nil {
		return nil, e
	}
	before := fingerprint(usage)
	paths := map[string]string{}
	updates := map[string]cacheDecision{}
	for _, id := range a.IDs {
		c, ok := book[id]
		if !ok || c.Task != a.Task || c.Kind == "location" || c.Kind == "group" || c.Kind == "dependency" || paths[id] != "" {
			return nil, errors.New("仅复核同一任务的专属缓存，不能选择混合目录、依赖或重复项")
		}
		if e = w.cacheInUse(c); e != nil {
			return nil, e
		}
		p, err := w.path(c.Path)
		if err != nil {
			return nil, err
		}
		scan, err := scanCache(p, false)
		if err != nil || scan.unsafe(c.Path) || scan.rootID == "" {
			return nil, errors.New("无法核实目录边界或受保护内容")
		}
		identity := unitIdentity(p, c)
		if identity == "" {
			return nil, errors.New("缓存目录身份不可用")
		}
		if a.State != "held" && a.State != "unknown" && usage.referenced(c) {
			return nil, errors.New("当前构建方案仍有引用，请保留")
		}
		paths[id] = c.Path
		updates[id] = cacheDecision{State: a.State, Evidence: a.Evidence, Stamp: scan.stamp, Identity: identity}
	}
	plan := fingerprint([]any{"review", w.Root, w.Actor, a.Task, before, paths, updates})
	out := Object{"plan": plan, "paths": paths, "state": a.State, "evidence": a.Evidence}
	if !a.Confirm {
		return out, nil
	}
	if a.Plan != plan {
		return out, errors.New("PLAN_CHANGED 缓存分类依据或目录已变更")
	}
	for id, d := range updates {
		d.At = now()
		usage.Notes[id] = d
	}
	return out, w.saveBuildBook(a.Task, usage)
}

func unitIdentity(dir string, c cacheEntry) string {
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeIrregular != 0 {
		return ""
	}
	stat, e := cacheStat(dir, info)
	if e != nil || stat.node == 0 {
		return ""
	}
	return fingerprint([]any{c, stat.disk, stat.node, info.ModTime().UnixNano()})
}

// Inspect roots only when recording a build, never walk their contents.
func (w *workspace) unitRefs(taskID string, r buildRecipe) (map[string]buildRef, error) {
	refs := map[string]buildRef{}
	if len(r.Units) == 0 && r.Cache == "" {
		return refs, nil
	}
	book, e := w.cacheBook()
	if e != nil {
		return nil, e
	}
	for _, id := range r.Units {
		if strings.HasPrefix(id, "unit-") {
			if e = w.expandGroups(book, taskID); e != nil {
				return nil, e
			}
			break
		}
	}
	for _, id := range append([]string{r.Cache}, r.Units...) {
		if id == "" {
			continue
		}
		c, ok := book[id]
		if !ok || c.Scope == "orphan" || c.Task != "" && c.Task != taskID || c.Kind == "group" {
			return nil, errors.New("编译方案引用了未知、非独占或其他任务的缓存单元")
		}
		if c.Task == "" || c.Kind == "dependency" || c.Kind == "location" && r.Complete && len(r.Units) > 0 {
			continue
		}
		p, err := w.path(c.Path)
		if err != nil {
			return nil, err
		}
		refs[id] = buildRef{Path: filepath.ToSlash(c.Path), Identity: unitIdentity(p, c)}
	}
	return refs, nil
}
