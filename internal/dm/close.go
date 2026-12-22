package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

type closeArgs struct {
	policy   closePolicy
	ID       string   `json:"id"`
	Plan     string   `json:"plan"`
	Confirm  bool     `json:"confirm"`
	Idle     bool     `json:"idle"`
	Summary  string   `json:"summary"`
	Detached []string `json:"detached"`
}
type retire struct {
	BackupRef    string `json:"backup_ref,omitempty" yaml:"backup_ref,omitempty"`
	Remote       string `json:"remote,omitempty"`
	RemoteBranch string `json:"remote_branch,omitempty" yaml:"remote_branch,omitempty"`
	Review       string `json:"review,omitempty"`
	ReviewState  string `json:"review_state,omitempty" yaml:"review_state,omitempty"`
	Pushed       string `json:"pushed,omitempty" yaml:"pushed,omitempty"`
	Target       string `json:"target,omitempty" yaml:"target,omitempty"`
	Resolution   string `json:"dependency_resolution,omitempty" yaml:"dependency_resolution,omitempty"`
	Repo         string `json:"repo"`
	Branch       string `json:"branch"`
	Worktree     string `json:"worktree"`
	Head         string `json:"head"`
	Base         string `json:"base"`
	Snapshot     string `json:"snapshot"`
	Attached     bool   `json:"attached"`
	Removed      bool   `json:"removed"`
}
type closePlan struct {
	Title    string       `json:"title"`
	Parent   string       `json:"from_task,omitempty" yaml:"from_task,omitempty"`
	Audit    *auditReport `json:"audit,omitempty"`
	Plan     string       `json:"plan"`
	ID       string       `json:"id"`
	Rev      int          `json:"revision"`
	Repos    []retire     `json:"repositories"`
	Sessions []string     `json:"sessions"`
	Blocked  []string     `json:"blocked"`
	State    string       `json:"state"`
}

type closePolicy struct {
	mode     string
	preserve bool
	scope    []string
}

func (w *workspace) retirement(t task, id string) (retire, error) {
	return w.retirementFor(t, id, closePolicy{})
}

func (w *workspace) retirementFor(t task, id string, policy closePolicy) (retire, error) {
	tr := t.Repos[id]
	if tr.PendingSync != nil {
		return retire{}, errSyncPending
	}
	r, g, e := w.repo(id)
	if e != nil {
		return retire{}, e
	}
	result := retire{Repo: id, Branch: tr.Branch, Worktree: tr.Worktree, Attached: tr.Attached,
		Remote: tr.Delivery.PushRemote, RemoteBranch: tr.Delivery.Source, Review: tr.Review, ReviewState: tr.ReviewState, Pushed: tr.Pushed, Target: tr.Delivery.Target}
	if tr.Origin != nil {
		result.Resolution = tr.Origin.Resolution
	}
	personal, e := w.personalBranch()
	if e != nil {
		return result, e
	}
	if tr.Branch == r.Primary || tr.Branch == r.Delivery.Target || tr.Branch == r.Base || tr.Branch == tr.Delivery.Target || tr.Branch == personal || g.branchName(tr.Branch) != nil || tr.Worktree != "worktrees/tasks/"+t.ID+"/"+id {
		return result, errors.New("分支或路径归属不符")
	}
	var rec recovery
	if e = optional(w.read(recoveryName(t.ID, id), &rec)); e != nil {
		return result, e
	}
	if rec.Phase != "" && rec.Phase != "verified" {
		return result, errors.New("仍有待恢复改动")
	}
	p, e := w.path(tr.Worktree)
	if e != nil {
		return result, e
	}
	result.Head, e = g.rev("refs/heads/" + tr.Branch)
	if e != nil {
		return result, e
	}
	if exists(p) {
		tree, e := linked(p, g, tr.Branch)
		if e != nil {
			return result, e
		}
		if e = tree.idle(); e != nil {
			return result, e
		}
		if clean, e := tree.clean(true); e != nil || !clean {
			return result, errors.New("存在本地文件或忽略文件，需先保存并核对")
		}
	} else if tr.Parked != "" && policy.mode != "" && result.Head == tr.Parked {
		result.Removed = true
	} else {
		if t.State != "closing" {
			return result, errors.New("任务工作树缺失")
		}
		var prior retire
		if e = w.read("tasks/"+t.ID+"/retire/"+id+".yaml", &prior); e != nil {
			return result, e
		}
		if prior.Branch != result.Branch || prior.Worktree != result.Worktree || result.Head != "" && prior.Head != result.Head {
			return result, errors.New("中断后分支或归属已变化")
		}
		result.Removed = true
	}
	if policy.mode == "park" {
		if result.Head == "" {
			return result, errors.New("无可恢复的本地分支")
		}
		return result, nil
	}
	if policy.preserve && result.Head != "" {
		result.BackupRef = "refs/dev-mgmt/finished/" + t.ID + "/" + result.Head
	} else if tr.Origin != nil {
		result.Base, e = w.formalBase(id, tr, g)
	} else {
		result.Base, e = w.baseID(id, r, g, tr.Base)
	}
	if e != nil {
		return result, e
	}
	if !policy.preserve && result.Head != "" && (result.Head != tr.Start || tr.Adopted) {
		if tr.Pushed == "" || result.Head != tr.Pushed {
			return result, errors.New("仍有未核实推送的提交")
		}
		if tr.Review != "" && tr.Merged == "" {
			return result, errors.New("尚未核实合入")
		}
		if result.Base == "" {
			return result, errors.New("缺少已交付基线")
		}
		included, e := g.ancestor(result.Head, result.Base)
		if e != nil {
			return result, e
		}
		if !included {
			if !objectID(tr.Merged) {
				return result, errors.New("交付内容未进入本地基线，请先核对或同步")
			}
			merged, e := g.ancestor(tr.Merged, result.Base)
			if e != nil || !merged {
				return result, errors.New("合入版本尚未进入基线")
			}
			// A squash receipt must also be backed by a content check.
			mergedTree, code, e := g.exec(nil, "merge-tree", "--write-tree", result.Base, result.Head)
			tree, e2 := g.run("rev-parse", result.Base+"^{tree}")
			if code != 0 || e != nil || e2 != nil || strings.TrimSpace(string(mergedTree)) != tree {
				return result, errors.New("压缩或变基后的内容无法自动验证，请保留分支")
			}
		}
	}
	result.Snapshot, e = g.rev("refs/dev-mgmt/snapshots/" + t.ID)
	return result, e
}
func (w *workspace) closePlan(t task) (closePlan, error) {
	return w.closePlanFor(t, closePolicy{})
}

func (w *workspace) closePlanFor(t task, policy closePolicy) (closePlan, error) {
	p := closePlan{ID: t.ID, Title: t.Title, Parent: t.Parent, Rev: t.Rev, State: t.State, Blocked: []string{}, Sessions: []string{}, Repos: []retire{}}
	if t.State == "closed" {
		return p, nil
	}
	if t.State == "creating" {
		p.Blocked = append(p.Blocked, "先恢复未完成的任务创建")
	}
	all, e := w.tasks()
	if e != nil {
		return p, e
	}
	for _, item := range all {
		if item.ID != t.ID && item.State != "closed" && slices.Contains(item.Depends, t.ID) && !slices.Contains(policy.scope, item.ID) {
			p.Blocked = append(p.Blocked, "依赖任务 "+item.ID)
		}
	}
	if e = w.deliveryClear(t.ID); e != nil {
		p.Blocked = append(p.Blocked, e.Error())
	}
	a, e := w.acceptance()
	if e != nil {
		return p, e
	}
	if a.Active != nil {
		if _, ok := a.Active.Version.Input.find(t.ID); ok {
			p.Blocked = append(p.Blocked, "验收批次 "+a.Active.ID)
		}
	}
	for _, q := range a.Queue {
		if q.Request.Task == t.ID {
			p.Blocked = append(p.Blocked, "尚有验收请求 "+q.Request.ID)
		}
	}
	if err := w.checkInstanceTask(t.ID, ""); err != nil {
		p.Blocked = append(p.Blocked, err.Error())
	}
	v, e := w.preview()
	if e != nil {
		return p, e
	}
	if v.Current != nil {
		if _, ok := v.Current.Input.find(t.ID); ok {
			p.Blocked = append(p.Blocked, "任务仍在预览，请核对交付并刷新")
		}
	}
	if v.Candidate != nil {
		if _, ok := v.Candidate.Input.find(t.ID); ok {
			p.Blocked = append(p.Blocked, "任务仍在预览候选中")
		}
	}
	if v.Pending != nil {
		if _, ok := v.Pending.find(t.ID); ok {
			p.Blocked = append(p.Blocked, "仍有待更新的预览依赖")
		}
	}
	var rt runtimeStatus
	if e = optional(w.read(endpointsFile, &rt)); e != nil {
		return p, e
	}
	if rt.Version != "" {
		var running version
		if valid(rt.Version) != nil {
			return p, errors.New("实际运行版本异常")
		}
		if e = w.read("state/previews/"+rt.Version+".yaml", &running); e != nil {
			return p, e
		}
		if _, ok := running.Input.find(t.ID); ok {
			p.Blocked = append(p.Blocked, "运行服务仍在使用任务版本")
		}
	}
	var s sessions
	if e = w.read(sessionsFile, &s); e != nil {
		return p, e
	}
	for _, item := range s.Others {
		if item.Task == t.ID && slices.Contains([]string{"development", "review", "troubleshooting"}, item.Role) {
			experiments, err := w.ownedExperiments(item.ID)
			if err != nil {
				return p, err
			}
			if len(experiments) > 0 {
				p.Blocked = append(p.Blocked, item.ID+" 仍有实验工作树")
			}
			if err := w.runIdle(item.ID); err != nil {
				p.Blocked = append(p.Blocked, item.ID+" "+err.Error())
			}
			if err := w.pictureClear(item); err != nil {
				p.Blocked = append(p.Blocked, item.ID+" "+err.Error())
			}
			p.Sessions = append(p.Sessions, item.ID)
		}
	}
	list, e := w.assets()
	if e != nil {
		return p, e
	}
	for _, x := range list.Items {
		if x.Task == t.ID && x.Removed == "" && x.Keep && w.verifyAsset(x) != nil {
			p.Blocked = append(p.Blocked, "成果异常 "+x.ID)
		}
	}
	for _, id := range keys(t.Repos) {
		if t.Repos[id].Retired {
			continue
		}
		r, err := w.retirementFor(t, id, policy)
		if err != nil {
			p.Blocked = append(p.Blocked, id+" "+err.Error())
		}
		p.Repos = append(p.Repos, r)
	}
	p.Plan = fingerprint(p)
	return p, nil
}
func closeTask(w *workspace, in closeArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	p, e := w.closePlanFor(t, in.policy)
	if e != nil {
		return nil, e
	}
	if !in.Confirm || t.State == "closed" {
		if t.State != "closed" {
			p.Audit = w.auditSummary(t.ID)
		}
		return p, nil
	}
	if p.Plan != in.Plan || len(p.Blocked) > 0 || !in.Idle || in.Summary == "" || safeText(in.Summary) != nil {
		return p, errors.New("计划已变化、仍有阻塞或未核实资源空闲及任务结论")
	}
	for _, item := range p.Repos {
		if item.Attached && !slices.Contains(in.Detached, item.Repo) {
			return p, errors.New("先核实桌面端已解除工作树挂接")
		}
	}
	if e = protectClosure(w, p); e != nil {
		return p, e
	}
	s, e := w.selected()
	if e != nil {
		return nil, e
	}
	s.Tasks = slices.DeleteFunc(s.Tasks, func(x entry) bool { return x.ID == t.ID })
	if e = w.save(selectionFile, s); e != nil {
		return nil, e
	}
	t.State = "closing"
	t.Summary = in.Summary
	if e = t.save(w); e != nil {
		return nil, e
	}
	if e = w.write("tasks/"+t.ID+"/result.md", "# "+t.Title+"\n\n"+in.Summary+"\n"); e != nil {
		return nil, e
	}
	for _, r := range p.Repos {
		current, e := w.retirementFor(t, r.Repo, in.policy)
		if e != nil || current != r {
			return p, errors.New("工作树状态已变化，请重新核对")
		}
		_, g, e := w.repo(r.Repo)
		if e != nil {
			return p, e
		}
		path, e := w.path(r.Worktree)
		if e != nil {
			return p, e
		}
		if !r.Removed || t.Repos[r.Repo].Parked != "" && r.Head != "" {
			if e = w.save("tasks/"+t.ID+"/retire/"+r.Repo+".yaml", r); e != nil {
				return p, e
			}
		}
		if !r.Removed {
			if _, e = g.run("worktree", "remove", path); e != nil {
				return p, e
			}
		}
		if exists(path) {
			return p, errors.New("工作树仍存在")
		}
		if r.Head != "" {
			listing, e := g.run("worktree", "list", "--porcelain", "-z")
			if e != nil {
				return p, e
			}
			if slices.Contains(paths(listing), "branch refs/heads/"+r.Branch) {
				return p, errors.New("分支仍被其他工作树占用")
			}
			if _, e = g.run("update-ref", "-d", "refs/heads/"+r.Branch, r.Head); e != nil {
				return p, e
			}
		}
		if r.Snapshot != "" {
			if _, e = g.run("update-ref", "-d", "refs/dev-mgmt/snapshots/"+t.ID, r.Snapshot); e != nil {
				return p, e
			}
		}
		if sha, e := g.rev("refs/heads/" + r.Branch); e != nil || sha != "" {
			return p, errors.New("分支仍存在")
		}
		t.Repos[r.Repo].Retired = true
		t.Repos[r.Repo].Attached = false
		if e = t.save(w); e != nil {
			return p, e
		}
	}
	return Object{"state": t.State, "archive_sessions": p.Sessions, "revision": t.Rev}, nil
}

type archivedArgs struct {
	ID       string            `json:"id"`
	Receipts map[string]string `json:"receipts"`
}

func archivedTask(w *workspace, in archivedArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if t.State == "closed" {
		return t, nil
	}
	if t.State != "closing" {
		return nil, errors.New("尚未进入完结流程")
	}
	for _, r := range t.Repos {
		if !r.Retired {
			return nil, errors.New("有待回收资源")
		}
	}
	if e = safeObject(in); e != nil {
		return nil, e
	}
	p, e := w.closePlan(t)
	if e != nil {
		return nil, e
	}
	for _, id := range p.Sessions {
		if e = w.pictureClear(session{ID: id, Task: t.ID}); e != nil {
			return p, e
		}
		if in.Receipts[id] == "" {
			return p, fmt.Errorf("缺少 %s 的归档回执", id)
		}
	}
	// If a crash happened after unbinding sessions, the new plan is empty.
	// Preserve the receipts already verified on the previous attempt.
	file := "local/archived/" + t.ID + ".yaml"
	var prior archivedArgs
	if e = optional(w.read(file, &prior)); e != nil {
		return nil, e
	}
	if in.Receipts == nil {
		in.Receipts = map[string]string{}
	}
	for id, receipt := range prior.Receipts {
		if incoming := in.Receipts[id]; incoming != "" && incoming != receipt {
			return nil, errors.New("已归档会话回执不一致")
		}
		in.Receipts[id] = receipt
	}
	if e = w.save(file, in); e != nil {
		return nil, e
	}
	var sessions sessions
	if e = w.read(sessionsFile, &sessions); e != nil {
		return nil, e
	}
	sessions.Others = slices.DeleteFunc(sessions.Others, func(x session) bool { return slices.Contains(p.Sessions, x.ID) })
	if e = w.save(sessionsFile, sessions); e != nil {
		return nil, e
	}
	index, e := w.memoryIndex()
	if e != nil {
		return nil, e
	}
	for _, r := range index.Records {
		if r.Fact.Scope == "task/"+t.ID && slices.Contains([]string{"active", "pending", "stale"}, r.State) {
			r.State = "archived"
			r.Reason = "任务完结"
			if e = index.update(w, r); e != nil {
				return nil, e
			}
		}
	}
	t.State = "closed"
	if e = t.save(w); e != nil {
		return t, e
	}
	return t, nil
}
