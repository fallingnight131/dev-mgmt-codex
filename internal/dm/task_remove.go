package dm

import (
	"errors"
	"fmt"
	"slices"
)

// A removed repository remains part of the task's history, but never
// participates in later delivery, inheritance, or cleanup of a new checkout.
type removedRepo struct {
	Repo    string   `json:"repo"`
	Head    string   `json:"head"`
	Deleted bool     `json:"branch_deleted" yaml:"branch_deleted"`
	At      string   `json:"at"`
	Record  taskRepo `json:"record"`
}

type removeArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Revision int    `json:"revision"`
	Delete   bool   `json:"delete_branch"`
	Idle     bool   `json:"idle"`
	Detached bool   `json:"detached"`
	Plan     string `json:"plan"`
	Confirm  bool   `json:"confirm"`
}

type removalPlan struct {
	Caches   any    `json:"cache_candidates,omitempty" yaml:"-"`
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Entry    retire `json:"repository"`
	Delete   bool   `json:"delete_branch" yaml:"delete_branch"`
	Plan     string `json:"plan"`
}

func (p removalPlan) hash(w *workspace, tr *taskRepo) string {
	p.Plan, p.Caches = "", nil
	return fingerprint([]any{"task remove", w.Root, p, tr})
}

func (w *workspace) checkRepoUsers(t task, id string) error {
	all, err := w.tasks()
	if err != nil {
		return err
	}
	tr := t.Repos[id]
	for _, other := range all {
		if other.ID == t.ID || other.State == "closed" {
			continue
		}
		r := other.Repos[id]
		if r != nil && !r.Retired && (r.Branch == tr.Branch || legacyBase(r, tr) ||
			r.Origin != nil && r.Origin.Task == t.ID || slices.Contains(other.Depends, t.ID)) {
			return fmt.Errorf("仓库仍被任务 %s 使用，请先核实依赖，必要时只释放工作树", other.ID)
		}
	}
	return nil
}

func removeRepo(w *workspace, in removeArgs) (any, error) {
	t, err := w.task(in.ID)
	if err != nil {
		return nil, err
	}
	tr := t.Repos[in.Repo]
	if err = w.manageTree(t, tr); err != nil {
		return nil, err
	}
	if err = stale(in.Revision, t.Rev); err != nil {
		return t, err
	}
	if err = w.checkTreeUse(t, in.Repo); err != nil {
		return nil, err
	}
	if err = w.checkRepoUsers(t, in.Repo); err != nil {
		return nil, err
	}
	_, g, err := w.repo(in.Repo)
	if err != nil {
		return nil, err
	}
	path, err := w.path("worktrees", "tasks", t.ID, in.Repo)
	if err != nil || tr.Worktree != w.rel(path) {
		return nil, errors.New("移除的工作树路径不匹配")
	}
	// Before deleting anything, bind the receipt to this revision and the
	// exact branch tip. Only a matching journal may explain a missing tree.
	journal := fmt.Sprintf("tasks/%s/removals/%s-%d.yaml", t.ID, in.Repo, t.Rev)
	p := removalPlan{ID: t.ID, Revision: t.Rev, Delete: in.Delete}
	head, err := g.rev("refs/heads/" + tr.Branch)
	if err != nil {
		return nil, err
	}
	missing := !exists(path)
	if missing && (tr.Parked == "" || head == "") {
		if err = w.read(journal, &p); err != nil || p.ID != t.ID || p.Revision != t.Rev ||
			p.Entry.Repo != in.Repo || p.Entry.Branch != tr.Branch || p.Entry.Worktree != tr.Worktree ||
			p.Plan != p.hash(w, tr) || head != p.Entry.Head && !(p.Delete && head == "") {
			return nil, errors.New("工作树或分支缺失且没有匹配的移除记录，请核对现场")
		}
		// If the branch still exists after an interruption, re-evaluate
		// repository protections and merge evidence before deleting it.
		if p.Delete && head != "" {
			prev := tr.Parked
			tr.Parked = head
			fresh, e := w.retirementFor(t, in.Repo, closePolicy{mode: "single"})
			tr.Parked = prev
			fresh.Removed = p.Entry.Removed
			if e != nil || fresh != p.Entry {
				return nil, errors.New("中断后分支保护或交付证据已变化，保留分支")
			}
		}
	} else {
		if missing != (tr.Parked != "") {
			return nil, errors.New("已释放的工作树路径重新被占用")
		}
		policy := closePolicy{mode: "park"}
		if in.Delete {
			if tr.Review != "" && tr.Merged == "" || tr.Pushed != "" && tr.Merged == "" || tr.Rewrite != nil {
				return nil, errors.New("分支已共享或仍有评审，请保留分支")
			}
			policy.mode = "single"
		}
		p.Entry, err = w.retirementFor(t, in.Repo, policy)
		if err != nil {
			return nil, err
		}
		if p.Entry.Head == "" || p.Entry.Head != head {
			return nil, errors.New("无法核实要移除的本地分支")
		}
		p.Plan = p.hash(w, tr)
	}
	if !in.Confirm {
		p.Caches = w.cacheHint(t.ID)
		return p, nil
	}
	if !in.Idle || tr.Attached && !in.Detached || p.Plan != in.Plan || p.Delete != in.Delete {
		return p, errors.New("PLAN_CHANGED 请核对移除计划、分支保留方式、空闲及解除挂接状态")
	}
	if !missing || tr.Parked != "" && head != "" {
		if err = w.save(journal, p); err != nil {
			return p, err
		}
	}
	if !missing {
		if _, err = g.run("worktree", "remove", path); err != nil {
			return p, err
		}
	}
	if exists(path) {
		return p, errors.New("工作树仍存在，请核实")
	}
	if p.Delete && head != "" {
		if err = removeLocalRef(g, tr.Branch, p.Entry.Head); err != nil {
			return p, err
		}
	}
	current, err := g.rev("refs/heads/" + tr.Branch)
	if err != nil || p.Delete && current != "" || !p.Delete && current != p.Entry.Head {
		return p, errors.New("本地分支状态已变化，请核实移除记录")
	}
	t.Removed = append(t.Removed, removedRepo{Repo: in.Repo, Head: p.Entry.Head, Deleted: p.Delete, Record: *tr, At: now()})
	delete(t.Repos, in.Repo)
	if tr.Origin != nil {
		hasSource := false
		for _, remaining := range t.Repos {
			hasSource = hasSource || remaining.Origin != nil
		}
		if !hasSource {
			t.Parent = ""
		}
	}
	return t, t.save(w)
}

func removeLocalRef(g git, branch, head string) error {
	listing, err := g.run("worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	if slices.Contains(paths(listing), "branch refs/heads/"+branch) {
		return errors.New("分支仍被其他工作树占用")
	}
	_, err = g.run("update-ref", "-d", "refs/heads/"+branch, head)
	return err
}
