package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Only the new repositories enter the durable creation intent. Existing
// checkouts and their indexes are outside the scope of both add and repair.
type repoAddition struct {
	Actor string   `json:"actor"`
	Repos []string `json:"repositories" yaml:"repositories"`
	Plan  string   `json:"plan"`
}

type addRepoArgs struct {
	ID       string                 `json:"id"`
	Revision int                    `json:"revision"`
	Repos    map[string]repoRequest `json:"repositories"`
	Owner    string                 `json:"owner"`
	Parent   string                 `json:"from_task"`
	Reason   string                 `json:"reason"`
	Plan     string                 `json:"plan"`
	Confirm  bool                   `json:"confirm"`
}

func (x session) ownsTask(id string) bool {
	return id != "" && x.ID != "" && x.Task == id && (x.Role == "development" || x.Role == "research")
}

func (w *workspace) taskSession(id string) error {
	var s sessions
	if err := w.read(sessionsFile, &s); err != nil {
		return err
	}
	if !s.find(w.Actor).ownsTask(id) {
		return errors.New("请由该任务绑定的会话操作")
	}
	return nil
}

func addRepos(w *workspace, in addRepoArgs) (any, error) {
	t, err := w.task(in.ID)
	if err != nil {
		return nil, err
	}
	var s sessions
	if err = w.read(sessionsFile, &s); err != nil {
		return nil, err
	}
	actor := s.find(w.Actor)
	if actor.Role != "primary" && !actor.ownsTask(t.ID) {
		return nil, errors.New("只有主会话或本任务会话可追加仓库")
	}
	if err = stale(in.Revision, t.Rev); err != nil {
		return t, err
	}
	if !openTask(t) || t.State == "paused" || t.State == "pending" && len(t.Repos) != 0 || len(in.Repos) == 0 {
		return nil, errors.New("请核对新增仓库，恢复暂停的任务或完成此前的接管")
	}
	if strings.TrimSpace(in.Reason) == "" || safeObject(in) != nil {
		return nil, errors.New("请说明本任务需要修改这些仓库的原因并脱敏")
	}
	if in.Parent != "" {
		desc, err := w.descendants(t.ID)
		if err != nil || in.Parent == t.ID || slices.Contains(desc, in.Parent) || t.Parent != "" && t.Parent != in.Parent {
			return nil, errors.New("代码来源不能形成环或改变已有派生关系")
		}
	}

	owners := map[string]string{}
	for id, input := range in.Repos {
		if valid(id) != nil || t.Repos[id] != nil {
			return nil, fmt.Errorf("请核对仓库 %s，已登记时复用或 task resume", id)
		}
		dir, e := w.path("worktrees", "tasks", t.ID, id)
		if e != nil || exists(dir) {
			return nil, fmt.Errorf("%s 目标工作树路径被占用或不可用", id)
		}
		owner := input.Owner
		if owner == "" {
			owner = in.Owner
		}
		if owner == "" {
			owner = w.Actor
		}
		x := s.find(owner)
		if !x.ownsTask(t.ID) || actor.Role != "primary" && owner != w.Actor {
			return nil, errors.New("追加仓库须指定本任务负责会话，任务会话只能给自己追加")
		}
		owners[id] = owner
		input.Owner, input.ownerChecked = owner, true
		in.Repos[id] = input
	}
	// Reuse the same baseline, remote, collision and carry-file checks as
	// task creation. The plan also binds task revision, writer and purpose.
	a := createTaskArgs{Title: t.Title, Parent: in.Parent, Repos: in.Repos, Depends: t.Depends}
	if in.Confirm {
		a.ID = t.ID
	}
	delta, plan, err := w.prepareTask(a, false)
	if err != nil {
		return nil, err
	}
	if plan.Plan != "" {
		plan.Plan = fingerprint([]any{"task add", w.Actor, t.ID, t.Rev, owners, in.Reason, plan.Plan})
	}
	for id, owner := range owners {
		req := plan.Repos[id]
		req.Owner = owner
		plan.Repos[id] = req
	}
	if in.Parent != "" && plan.Plan != "" {
		inherited := false
		for _, r := range delta.Repos {
			inherited = inherited || r.Origin != nil
		}
		if !inherited {
			return nil, errors.New("没有继承来源仓库的代码，请移除 from_task")
		}
		t.Parent = in.Parent
	}
	if !in.Confirm {
		return plan, nil
	}
	if plan.Plan == "" || in.Plan != plan.Plan {
		return plan, errors.New("PLAN_CHANGED 追加仓库范围、负责人或基线已变化，请重新确认")
	}
	if t.Repos == nil {
		t.Repos = map[string]*taskRepo{}
	}
	for id, r := range delta.Repos {
		r.AddedFor = in.Reason
		// Before v0.15, the only topic hint might be the title of a
		// dedicated research session. Retain it when real documents exist.
		if t.ResearchTopic == "" && s.find(r.Owner).Role == "research" && portable(t.Title) {
			if docs, e := w.researchPaths(t.Title, nil); e == nil && len(docs) > 0 {
				t.ResearchTopic = t.Title
			}
		}
		t.Repos[id] = r
	}
	t.State = "creating"
	t.Addition = &repoAddition{Actor: w.Actor, Repos: keys(delta.Repos), Plan: plan.Plan}
	if err = t.save(w); err != nil {
		return nil, err
	}
	return w.createTrees(t)
}

// An older dedicated research conversation can become the writer on its
// first confirmed checkout. Never promote a shared or unrelated session.
func (w *workspace) activateOwners(t task) error {
	var s sessions
	if err := w.read(sessionsFile, &s); err != nil {
		return err
	}
	changed := false
	for _, id := range t.Addition.Repos {
		r := t.Repos[id]
		if r == nil || r.Adopted || !s.find(r.Owner).ownsTask(t.ID) {
			return errors.New("追加记录或任务负责人已变化")
		}
		for i, x := range s.Others {
			if x.ID == r.Owner && x.Role == "research" {
				s.Others[i].Role = "development"
				changed = true
			}
		}
	}
	if changed {
		return w.save(sessionsFile, s)
	}
	return nil
}
