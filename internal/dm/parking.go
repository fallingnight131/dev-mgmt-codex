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
	Plan     string `json:"plan,omitempty"`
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

func (w *workspace) manageTree(t task, tr *taskRepo) error {
	if !openTask(t) || t.State == "pending" || tr == nil || tr.Retired {
		return errors.New("仓库未登记、尚未接管或已回收")
	}
	if w.require("primary") == nil || tr.Owner == w.Actor && w.dev(w.Actor, t.ID) == nil {
		return nil
	}
	return errors.New("职责不匹配，请由主会话或该仓库负责人操作")
}

func (w *workspace) checkTreeUse(t task, repo string) error {
	tr := t.Repos[repo]
	if tr.PendingSync != nil {
		return errSyncPending
	}
	if err := w.nativeIdle(t.ID, repo); err != nil {
		return err
	}
	if err := w.runIdle(tr.Owner); err != nil {
		return err
	}
	if err := w.checkInstanceTask(t.ID, repo); err != nil {
		return err
	}
	a, err := w.acceptance()
	if err != nil {
		return err
	}
	for _, active := range a.batches() {
		if input, ok := active.Version.Input.find(t.ID); ok {
			if _, used := input.Repos[repo]; used || len(input.Repos) == 0 {
				return errors.New("任务仍在验收中")
			}
		}
	}
	for _, q := range a.Queue {
		if q.Request.Task == t.ID {
			return errors.New("任务仍在验收队列中")
		}
	}
	return nil
}

func parkTree(w *workspace, in parkArgs) (any, error) {
	if e := w.require("primary", "development"); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = stale(in.Revision, t.Rev); e != nil {
		return nil, e
	}
	tr := t.Repos[in.Repo]
	if err := w.manageTree(t, tr); err != nil {
		return nil, err
	}
	if tr.Parked != "" {
		return t, nil
	}
	if e = w.checkTreeUse(t, in.Repo); e != nil {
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
			return Object{"id": t.ID, "repo": in.Repo, "revision": t.Rev, "head": sha, "path": tr.Worktree, "removed": true, "plan": prior.Plan}, nil
		}
		if !in.Idle || in.Head != sha || tr.Attached && !in.Detached || prior.Plan != in.Plan {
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
	plan := Object{"id": t.ID, "revision": t.Rev, "repo": in.Repo, "path": tr.Worktree, "branch": tr.Branch, "head": sha, "attached": tr.Attached}
	plan["plan"] = fingerprint([]any{w.Root, "task park", plan})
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
	if !in.Confirm {
		plan["cache_candidates"] = w.cacheHint(t.ID)
		return plan, nil
	}
	if (t.State != "paused" || in.Plan != "") && in.Plan != plan["plan"] {
		return plan, errors.New("PLAN_CHANGED 请先预检本次释放的单个工作树")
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
	if e := w.require("primary", "development"); e != nil {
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
	tr := t.Repos[in.Repo]
	if e = w.manageTree(t, tr); e != nil {
		return nil, e
	}
	if tr.Parked == "" {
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
