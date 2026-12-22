package dm

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
)

func reserveTask(w *workspace, in confirmation) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	type counter struct {
		Last int `json:"last"`
	}
	var state counter
	file := "local/task-counter.yaml"
	if e := optional(w.read(file, &state)); e != nil {
		return nil, e
	}
	tasks, e := w.tasks()
	if e != nil {
		return nil, e
	}
	state.Last = max(state.Last, 1000)
	for _, t := range tasks {
		if n, e := strconv.Atoi(t.ID); e == nil && n > state.Last {
			state.Last = n
		}
	}
	var s sessions
	if e = w.read(sessionsFile, &s); e != nil {
		return nil, e
	}
	for _, x := range s.Others {
		if n, e := strconv.Atoi(x.Task); e == nil && n > state.Last {
			state.Last = n
		}
	}
	if state.Last >= 999999999 {
		return nil, errors.New("编号范围异常，请核对已有任务")
	}
	state.Last++
	return Object{"id": strconv.Itoa(state.Last)}, w.save(file, state)
}

type parkArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Revision int    `json:"revision"`
	Head     string `json:"head"`
	Detached bool   `json:"detached"`
	Idle     bool   `json:"idle"`
	Confirm  bool   `json:"confirm"`
}

type parkingRecord struct {
	Request parkArgs
	Branch  string
}

func parkTree(w *workspace, in parkArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = stale(in.Revision, t.Rev); e != nil {
		return nil, e
	}
	if t.State != "paused" {
		return nil, errors.New("释放单棵工作树前先暂停任务")
	}
	tr, ok := t.Repos[in.Repo]
	if !ok || tr.Retired {
		return nil, errors.New("仓库未登记或已回收")
	}
	if tr.PendingSync != nil {
		return nil, errSyncPending
	}
	if tr.Parked != "" {
		return t, nil
	}
	if e = w.runIdle(tr.Owner); e != nil {
		return nil, e
	}
	if e = w.checkInstanceTask(t.ID, in.Repo); e != nil {
		return nil, e
	}
	// A crash may leave the directory removed but the task record unwritten.
	// Only reconcile a removal for this exact revision, path and branch tip.
	journal := "tasks/" + t.ID + "/parking/" + in.Repo + ".yaml"
	path, e := w.path("worktrees", "tasks", t.ID, in.Repo)
	if e != nil {
		return nil, e
	}
	if !exists(path) {
		var saved parkingRecord
		if e = w.read(journal, &saved); e != nil {
			return nil, e
		}
		prior := saved.Request
		_, original, e := w.repo(in.Repo)
		if e != nil {
			return nil, e
		}
		sha, err := original.rev("refs/heads/" + tr.Branch)
		if err != nil || sha == "" || saved.Branch != tr.Branch || prior.ID != t.ID || prior.Repo != in.Repo || prior.Revision != t.Rev || prior.Head != sha || tr.Worktree != w.rel(path) {
			return nil, errors.New("释放中断后分支或任务归属变化，请保留现场")
		}
		if !in.Confirm {
			return Object{"id": t.ID, "repo": in.Repo, "revision": t.Rev, "head": sha, "path": tr.Worktree, "removed": true}, nil
		}
		if !in.Idle || in.Head != sha || tr.Attached && !in.Detached {
			return nil, errors.New("请核对中断前的释放计划")
		}
		tr.Parked = sha
		tr.Attached = false
		e = t.save(w)
		return t, e
	}
	g, e := w.checkout(t, in.Repo, false)
	if e != nil {
		return nil, e
	}
	sha, e := g.rev("HEAD")
	if e != nil || sha == "" {
		return nil, errors.New("没有可靠的分支引用")
	}
	plan := Object{"id": t.ID, "revision": t.Rev, "repo": in.Repo, "path": tr.Worktree, "head": sha, "attached": tr.Attached}
	if e = g.idle(); e != nil {
		return plan, e
	}
	if clean, e := g.clean(true); e != nil || !clean {
		return plan, errors.New("存在未保存改动或忽略文件，保留工作树")
	}
	var rec recovery
	if e = optional(w.read(recoveryName(t.ID, in.Repo), &rec)); e != nil {
		return nil, e
	}
	if rec.Phase != "" && rec.Phase != "verified" {
		return plan, errors.New("存在未恢复记录")
	}
	p, e := w.preview()
	if e != nil {
		return nil, e
	}
	for _, v := range []*version{p.Current, p.Candidate} {
		if v != nil {
			if _, ok := v.Input.find(t.ID); ok {
				return plan, errors.New("仍有预览依赖，请先核对并移出本次组合")
			}
		}
	}
	if p.Pending != nil {
		if _, ok := p.Pending.find(t.ID); ok {
			return plan, errors.New("仍有待更新的预览依赖")
		}
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	if a.Active != nil {
		if _, ok := a.Active.Version.Input.find(t.ID); ok {
			return plan, errors.New("任务仍在验收中")
		}
	}
	for _, q := range a.Queue {
		if q.Request.Task == t.ID {
			return plan, errors.New("任务仍在验收队列中")
		}
	}
	if !in.Confirm {
		return plan, nil
	}
	if !in.Idle || tr.Attached && !in.Detached || sha != in.Head {
		return plan, errors.New("请重新核对提交、工作树挂接和资源占用")
	}
	_, original, e := w.repo(in.Repo)
	if e != nil {
		return plan, e
	}
	if e = w.save(journal, parkingRecord{in, tr.Branch}); e != nil {
		return plan, e
	}
	if _, e = original.run("worktree", "remove", g.dir); e != nil {
		return plan, e
	}
	tr.Parked = sha
	tr.Attached = false
	if e = t.save(w); e != nil {
		return plan, e
	}
	return t, nil
}
func resumeTree(w *workspace, in parkArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = stale(in.Revision, t.Rev); e != nil {
		return nil, e
	}
	tr, ok := t.Repos[in.Repo]
	if !ok || tr.Retired || tr.Parked == "" || t.State != "paused" {
		return nil, errors.New("当前任务没有可恢复的检出")
	}
	expected := "worktrees/tasks/" + t.ID + "/" + in.Repo
	if tr.Worktree != expected {
		return nil, errors.New("任务工作树路径已变化")
	}
	dir, e := w.path(expected)
	if e != nil {
		return nil, e
	}
	_, g, e := w.repo(in.Repo)
	if e != nil {
		return nil, e
	}
	if sha, e := g.rev("refs/heads/" + tr.Branch); e != nil || sha != tr.Parked || g.branchName(tr.Branch) != nil {
		return nil, errors.New("暂停后分支已变化，请核对原版本")
	}
	if !exists(dir) {
		if _, e = g.run("worktree", "add", dir, tr.Branch); e != nil {
			return nil, e
		}
	}
	if _, e = linked(dir, g, tr.Branch); e != nil {
		return nil, e
	}
	tr.Parked = ""
	if e = t.save(w); e != nil {
		return nil, e
	}
	return t, nil
}

// A dependent repair branch is allowed to start only from a named committed
// task branch. It remains compatible with the prerequisite's formal baseline.
func (w *workspace) prerequisite(t task, repo, base string) (string, error) {
	for _, id := range t.Depends {
		prior, e := w.task(id)
		if e != nil {
			return "", e
		}
		if tr, ok := prior.Repos[repo]; ok && tr.Branch == base {
			if tr.Retired || tr.Parked != "" || slices.Contains([]string{"pending", "closing", "closed", "creating"}, prior.State) {
				return "", fmt.Errorf("前置任务 %s 尚未就绪", id)
			}
			return tr.Base, nil
		}
	}
	return "", nil
}
