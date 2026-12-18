package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const previewFile = "state/preview.yaml"
const acceptanceFile = "state/acceptance.yaml"

type inputTask struct {
	ID      string              `json:"id"`
	Repos   map[string]snapshot `json:"repositories" yaml:"repositories"`
	Depends []string            `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
}
type target struct {
	Base string `json:"base"`
	SHA  string `json:"sha"`
}
type composition struct {
	Branch string            `json:"branch"`
	Bases  map[string]target `json:"bases"`
	Tasks  []inputTask       `json:"tasks"`
}

func (c composition) find(id string) (inputTask, bool) {
	for _, x := range c.Tasks {
		if x.ID == id {
			return x, true
		}
	}
	return inputTask{}, false
}

type version struct {
	ID      string            `json:"id"`
	Input   composition       `json:"input"`
	Heads   map[string]string `json:"heads"`
	Created string            `json:"created"`
}
type previewState struct {
	Current   *version          `json:"current,omitempty" yaml:"current,omitempty"`
	Candidate *version          `json:"candidate,omitempty" yaml:"candidate,omitempty"`
	Previous  string            `json:"previous,omitempty"`
	Pending   *composition      `json:"pending,omitempty" yaml:"pending,omitempty"`
	Status    string            `json:"status"`
	Blocked   map[string]string `json:"blocked,omitempty"`
	Conflicts []string          `json:"conflicts,omitempty"`
}

func (w *workspace) preview() (previewState, error) {
	var s previewState
	e := optional(w.read(previewFile, &s))
	return s, e
}
func (w *workspace) frozen() (bool, error) {
	var a struct{ Active *struct{ ID string } }
	err := optional(w.read(acceptanceFile, &a))
	return a.Active != nil, err
}

type selectArgs struct {
	Tasks   []string `json:"tasks"`
	Confirm bool     `json:"confirm"`
}

func selectPreview(w *workspace, a selectArgs) (any, error) {
	if err := w.require("primary"); err != nil {
		return nil, err
	}
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	if a.Tasks == nil {
		return nil, errors.New("需明确给出 tasks，空数组代表仅预览基线")
	}
	old, e := w.selected()
	if e != nil {
		return nil, e
	}
	next := selection{Tasks: []entry{}}
	for _, id := range a.Tasks {
		i := slices.IndexFunc(old.Tasks, func(x entry) bool { return x.ID == id })
		if i < 0 {
			return nil, errors.New("清单中没有该任务或 ID 重复")
		}
		t, err := w.task(id)
		if err != nil {
			return nil, err
		}
		if slices.Contains([]string{"closing", "closed", "creating"}, t.State) {
			return nil, errors.New("当前任务无法参与预览")
		}
		for _, dep := range t.Depends {
			prior, err := w.task(dep)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(a.Tasks, dep) && prior.State != "closed" {
				return nil, fmt.Errorf("任务 %s 依赖 %s，需核对基线或一并调整", id, dep)
			}
		}
		next.Tasks = append(next.Tasks, entry{id, t.Title, true})
		old.Tasks = slices.Delete(old.Tasks, i, i+1)
	}
	for _, x := range old.Tasks {
		x.Enabled = false
		next.Tasks = append(next.Tasks, x)
	}
	return next, w.save(selectionFile, next)
}

type refreshArgs struct {
	Bases   map[string]string `json:"bases"`
	Tasks   []string          `json:"tasks"`
	Version string            `json:"version"`
	Confirm bool              `json:"confirm"`
	Prepare bool              `json:"prepare_only"`
}

func refreshPreview(w *workspace, a refreshArgs) (any, error) {
	if err := w.require("operations", "primary"); err != nil {
		return nil, err
	}
	if a.Version != "" || len(a.Bases) > 0 || a.Tasks != nil {
		if err := approval(a.Confirm); err != nil {
			return nil, err
		}
	}
	return w.refresh(a)
}
func (w *workspace) inputs(a refreshArgs, blocked map[string]string) (composition, error) {
	var c composition
	branch, e := w.personalBranch()
	if e != nil {
		return c, e
	}
	catalog, e := w.catalog()
	if e != nil {
		return c, e
	}
	c = composition{branch, map[string]target{}, []inputTask{}}
	for id := range a.Bases {
		if _, ok := catalog.Repos[id]; !ok {
			return c, errors.New("未知仓库基线")
		}
	}
	for _, id := range keys(catalog.Repos) {
		if e := valid(id); e != nil {
			return c, e
		}
		r, g, e := w.repo(id)
		if e != nil {
			return c, e
		}
		base := r.Base
		if other, ok := a.Bases[id]; ok {
			base = other
		}
		if e := g.branchName(branch); e != nil || branch == r.Primary || branch == base || branch == r.Delivery.Target {
			return c, errors.New("个人主干与已登记分支冲突或名称无效")
		}
		sha, e := w.baseID(id, r, g, base)
		if e != nil {
			return c, e
		}
		if sha == "" {
			who, e := w.person(id, "")
			if e != nil {
				return c, e
			}
			sha, e = g.as(who).emptyBase()
			if e != nil {
				return c, e
			}
		}
		c.Bases[id] = target{base, sha}
	}
	selected, e := w.selected()
	if e != nil {
		return c, e
	}
	ids := a.Tasks
	if ids == nil {
		for _, x := range selected.Tasks {
			if x.Enabled {
				ids = append(ids, x.ID)
			}
		}
	}
	for _, id := range ids {
		if _, ok := c.find(id); ok {
			return c, errors.New("重复任务")
		}
		t, e := w.task(id)
		if e != nil {
			return c, e
		}
		if slices.Contains([]string{"creating", "pending", "closed", "closing", "paused"}, t.State) {
			blocked[id] = t.State
			continue
		}
		for rid, tr := range t.Repos {
			if tr.Base != c.Bases[rid].Base {
				dep, err := w.prerequisite(t, rid, tr.Base)
				if err != nil || dep != c.Bases[rid].Base {
					blocked[id] = "需要基线 " + tr.Base
				}
			}
		}
		if blocked[id] != "" {
			continue
		}
		snaps, e := w.snapshotTask(t)
		if e != nil {
			return c, fmt.Errorf("保留当前预览，快照尚未就绪: %w", e)
		}
		ready := false
		for rid, snap := range snaps {
			if snap.Commit == c.Bases[rid].SHA {
				continue
			}
			_, g, e := w.repo(rid)
			if e != nil {
				return c, e
			}
			delivered, e := g.ancestor(snap.Commit, c.Bases[rid].SHA)
			if e != nil {
				return c, e
			}
			if !delivered {
				ready = true
			}
		}
		if !ready {
			blocked[id] = "尚无独立增量或已进入基线"
			continue
		}
		c.Tasks = append(c.Tasks, inputTask{id, snaps, t.Depends})
	}
	if e := w.filterDisputes(&c, blocked); e != nil {
		return c, e
	}
	for changed := true; changed; {
		changed = false
		for _, item := range c.Tasks {
			for _, dep := range item.Depends {
				if _, ok := c.find(dep); ok {
					continue
				}
				t, e := w.task(dep)
				if e != nil {
					return c, e
				}
				if t.State != "closed" && blocked[item.ID] == "" {
					blocked[item.ID] = "等待依赖 " + dep
					changed = true
				}
			}
		}
		c.Tasks = slices.DeleteFunc(c.Tasks, func(x inputTask) bool { return strings.HasPrefix(blocked[x.ID], "等待依赖 ") })
	}
	return c, nil
}

type collision struct {
	ID    string      `json:"id"`
	Repo  string      `json:"repo"`
	Task  string      `json:"task"`
	Paths []string    `json:"paths"`
	Input composition `json:"input"`
	At    string      `json:"at"`
}

func (w *workspace) compose(c composition) (version, *collision, error) {
	v := version{ID: "preview-" + fingerprint(c)[:24], Input: c, Heads: map[string]string{}, Created: now()}
	var prior version
	if e := optional(w.read("state/previews/"+v.ID+".yaml", &prior)); e != nil {
		return v, nil, e
	}
	if prior.ID == v.ID && fingerprint(prior.Input) == fingerprint(c) {
		retained, e := w.retained(prior)
		if e != nil {
			return v, nil, e
		}
		if retained {
			return prior, nil, nil
		}
	}
	for _, id := range keys(c.Bases) {
		_, g, e := w.repo(id)
		if e != nil {
			return v, nil, e
		}
		who, e := w.person(id, "")
		if e != nil {
			return v, nil, e
		}
		g = g.as(who)
		first := c.Bases[id].SHA
		current := first
		for _, x := range c.Tasks {
			s, ok := x.Repos[id]
			if !ok || s.Commit == first || s.Commit == current {
				continue
			}
			// Only permit an unrelated root for the first commit of an
			// initially empty repository, never to mask a wrong baseline.
			args := []string{"merge-tree", "--write-tree", "--name-only", "-z"}
			if xbase, e := g.rev("refs/dev-mgmt/empty-base"); e != nil {
				return v, nil, e
			} else if xbase == first {
				args = append(args, "--allow-unrelated-histories")
			}
			out, code, e := g.exec(nil, append(args, current, s.Commit)...)
			if code == 1 {
				parts := paths(string(out))
				conflict := &collision{ID: "merge-" + fingerprint([]any{c, id, x.ID})[:20], Repo: id, Task: x.ID, Input: c, At: now()}
				for i := 1; i < len(parts) && parts[i] != ""; i++ {
					conflict.Paths = append(conflict.Paths, parts[i])
				}
				return v, conflict, nil
			}
			if e != nil {
				return v, nil, e
			}
			tree, _, _ := strings.Cut(string(out), "\x00")
			current, e = g.tempCommit(strings.TrimSpace(tree), current, s.Commit)
			if e != nil {
				return v, nil, e
			}
		}
		v.Heads[id] = current
	}
	return v, nil, nil
}

// Fall back across the whole task, including dependents. Never silently
// re-enable a deselected task or remove one already running.
func (w *workspace) retryComposition(c composition, conf *collision, old *version, blocked map[string]string) (composition, bool, error) {
	revert := map[string]bool{conf.Task: true}
	if old != nil {
		_, running := old.Input.find(conf.Task)
		if running {
			for _, x := range c.Tasks {
				if x.ID == conf.Task {
					break
				}
				s, ok := x.Repos[conf.Repo]
				if !ok {
					continue
				}
				_, g, e := w.repo(conf.Repo)
				if e != nil {
					return c, false, e
				}
				diff, e := g.run("diff", "--no-renames", "--name-only", "-z", c.Bases[conf.Repo].SHA, s.Commit)
				if e != nil {
					return c, false, e
				}
				for _, p := range paths(diff) {
					if slices.Contains(conf.Paths, p) {
						revert[x.ID] = true
					}
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, x := range c.Tasks {
			if revert[x.ID] {
				continue
			}
			for _, dep := range x.Depends {
				if revert[dep] {
					changed = true
					revert[x.ID] = true
				}
			}
		}
	}
	result := c
	result.Tasks = []inputTask{}
	for _, x := range c.Tasks {
		if revert[x.ID] {
			var prev inputTask
			exists := false
			if old != nil {
				prev, exists = old.Input.find(x.ID)
			}
			if !exists {
				blocked[x.ID] = "冲突，未进入当前预览"
				continue
			}
			if fingerprint(prev) != fingerprint(x) {
				blocked[x.ID] = "冲突，沿用旧版本"
				x = prev
			}
		}
		result.Tasks = append(result.Tasks, x)
	}
	return result, fingerprint(c) != fingerprint(result), nil
}

func (w *workspace) refresh(a refreshArgs) (previewState, error) {
	s, e := w.preview()
	if e != nil {
		return s, e
	}
	frozen, e := w.frozen()
	if e != nil {
		return s, e
	}
	s.Blocked = map[string]string{}
	s.Conflicts = nil
	var c composition
	var historical *version
	if a.Version != "" {
		if a.Tasks != nil || len(a.Bases) > 0 || valid(a.Version) != nil {
			return s, errors.New("旧版本不可混用其他输入")
		}
		var saved version
		if e = w.read("state/previews/"+a.Version+".yaml", &saved); e != nil {
			return s, e
		}
		if saved.ID != a.Version || saved.ID != "preview-"+fingerprint(saved.Input)[:24] {
			return s, errors.New("预览版本记录不一致")
		}
		retained, err := w.retained(saved)
		if err != nil || !retained {
			return s, errors.New("指定的预览引用已释放或发生变化")
		}
		historical = &saved
		c = saved.Input
	} else {
		c, e = w.inputs(a, s.Blocked)
		if e != nil {
			return s, e
		}
	}
	desired := c
	s.Pending = &desired
	if frozen {
		s.Status = "frozen"
		return s, w.save(previewFile, s)
	}
	for attempts := len(c.Tasks) + 1; attempts > 0; attempts-- {
		if s.Current != nil && fingerprint(c) == fingerprint(s.Current.Input) {
			if e = w.verifyVersion(s.Current); e != nil {
				return s, e
			}
			s.Status = "unchanged"
			s.Candidate = nil
			if len(s.Conflicts) == 0 {
				s.Pending = nil
			} else {
				s.Status = "fallback"
			}
			return s, w.save(previewFile, s)
		}
		var v version
		var conflict *collision
		if historical != nil {
			v = *historical
		} else {
			v, conflict, e = w.compose(c)
			if e != nil {
				return s, e
			}
		}
		if conflict != nil {
			s.Conflicts = append(s.Conflicts, conflict.ID)
			if e = w.save("state/conflicts/"+conflict.ID+".yaml", conflict); e != nil {
				return s, e
			}
			retry, changed, err := w.retryComposition(c, conflict, s.Current, s.Blocked)
			if err != nil {
				return s, err
			}
			if !changed || len(retry.Tasks) == 0 && s.Current == nil {
				break
			}
			c = retry
			continue
		}
		var live runtimeStatus
		if e = optional(w.read(endpointsFile, &live)); e != nil {
			return s, e
		}
		if a.Prepare || len(live.Services) > 0 {
			for _, id := range keys(v.Heads) {
				_, g, err := w.repo(id)
				if err != nil {
					return s, err
				}
				if _, err = g.run("update-ref", "refs/dev-mgmt/previews/"+v.ID, v.Heads[id]); err != nil {
					return s, err
				}
			}
			if e = w.save("state/previews/"+v.ID+".yaml", v); e != nil {
				return s, e
			}
			s.Candidate = &v
			s.Status = "prepared"
			return s, w.save(previewFile, s)
		}
		if e = w.publish(&s, &v); e != nil {
			return s, e
		}
		return s, nil
	}
	s.Status = "conflict"
	return s, w.save(previewFile, s)
}

type transition struct {
	ID            string
	Original      git
	Path          string
	Branch        string
	Before, After string
}

func (t transition) verify() error {
	if t.Before == "" {
		sha, e := t.Original.rev("refs/heads/" + t.Branch)
		if e != nil {
			return e
		}
		if exists(t.Path) || sha != "" {
			return errors.New("拒绝接管已有个人分支或工作树")
		}
		return nil
	}
	g, e := linked(t.Path, t.Original, t.Branch)
	if e != nil {
		return e
	}
	if e = g.idle(); e != nil {
		return e
	}
	sha, e := g.rev("HEAD")
	if e != nil {
		return e
	}
	clean, e := g.clean(false)
	if e != nil {
		return e
	}
	if sha != t.Before || !clean {
		return fmt.Errorf("PREVIEW_MODIFIED %s 预览工作树已被外部修改", t.ID)
	}
	if t.Before != t.After {
		return g.overlap(t.After)
	}
	return nil
}
func (t transition) apply() error {
	if e := t.verify(); e != nil {
		return e
	}
	if t.Before == t.After {
		return nil
	}
	if t.Before == "" {
		if e := os.MkdirAll(filepath.Dir(t.Path), 0700); e != nil {
			return e
		}
		_, e := t.Original.run("worktree", "add", "--quiet", "-b", t.Branch, t.Path, t.After)
		return e
	}
	_, e := t.Original.checkoutAt(t.Path).run("reset", "--keep", t.After)
	return e
}
func (w *workspace) transition(id string, old, new *version) (transition, error) {
	if e := valid(id); e != nil {
		return transition{}, e
	}
	_, g, e := w.repo(id)
	if e != nil {
		return transition{}, e
	}
	who, e := w.person(id, "")
	if e != nil {
		return transition{}, e
	}
	p, e := w.path("worktrees", "preview", id)
	if e != nil {
		return transition{}, e
	}
	t := transition{id, g.as(who), p, new.Input.Branch, "", new.Heads[id]}
	if e = g.branchName(t.Branch); e != nil {
		return t, e
	}
	if old != nil {
		if old.Input.Branch != new.Input.Branch {
			return t, errors.New("个人主干别名已变，请先交接原预览")
		}
		t.Before = old.Heads[id]
	}
	if sha, e := g.rev(t.After); e != nil || sha == "" || sha != t.After {
		return t, errors.New("无效的预览提交")
	}
	return t, nil
}
func (w *workspace) verifyVersion(v *version) error {
	if v == nil {
		return errors.New("预览尚未创建")
	}
	for _, id := range keys(v.Heads) {
		t, e := w.transition(id, v, v)
		if e != nil {
			return e
		}
		if e = t.verify(); e != nil {
			return e
		}
	}
	return nil
}
func (w *workspace) publish(s *previewState, v *version) error {
	var plan []transition
	for _, id := range keys(v.Heads) {
		t, e := w.transition(id, s.Current, v)
		if e != nil {
			return e
		}
		if e = t.verify(); e != nil {
			return e
		}
		plan = append(plan, t)
	}
	for _, t := range plan {
		if _, e := t.Original.run("update-ref", "refs/dev-mgmt/previews/"+v.ID, t.After); e != nil {
			return e
		}
	}
	if e := w.save("state/previews/"+v.ID+".yaml", v); e != nil {
		return e
	}
	if e := w.save("state/preview-transition.yaml", Object{"target": v.ID, "status": "preparing"}); e != nil {
		return e
	}
	rollback := func(n int, cause error) error {
		errs := []error{cause}
		for j := n - 1; j >= 0; j-- {
			undo := plan[j]
			if undo.Before == "" {
				errs = append(errs, fmt.Errorf("保留新建工作树待核对 %s", undo.Path))
				continue
			}
			undo.Before, undo.After = undo.After, undo.Before
			errs = append(errs, undo.apply())
		}
		return errors.Join(errs...)
	}
	for i, t := range plan {
		if e := t.apply(); e != nil {
			return rollback(i, e)
		}
	}
	// Only publish the in-memory version after the authoritative record
	// succeeds. A failed write must also undo already switched checkouts.
	next := *s
	if s.Current != nil {
		next.Previous = s.Current.ID
	}
	next.Current = v
	next.Candidate = nil
	next.Status = "updated"
	if len(s.Conflicts) == 0 {
		next.Pending = nil
	} else {
		next.Status = "fallback"
	}
	if e := w.save(previewFile, next); e != nil {
		return rollback(len(plan), e)
	}
	*s = next
	return w.save("state/preview-transition.yaml", Object{"target": v.ID, "status": "complete"})
}
