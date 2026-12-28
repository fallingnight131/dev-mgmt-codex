package dm

import (
	"errors"
	"fmt"
	"strings"
)

type fetchArgs struct {
	Repo           string `json:"repo"`
	Base           string `json:"base"`
	ExpectedRef    string `json:"expected_ref,omitempty"`
	ExpectedRemote string `json:"expected_remote_hash,omitempty"`
	Confirm        bool   `json:"confirm,omitempty"`
}
type fetched struct {
	Repo   string `json:"repo"`
	Base   string `json:"base"`
	Ref    string `json:"ref"`
	Origin string `json:"remote_hash" yaml:"remote_hash"`
	SHA    string `json:"sha"`
	At     string `json:"at"`
}

func fetchFile(id, base string) string {
	return "state/fetch/" + id + "/" + digest([]byte(base)) + ".yaml"
}
func gitFetch(w *workspace, a fetchArgs) (any, error) {
	if e := w.require("primary", "development", "operations"); e != nil {
		return nil, e
	}
	if e := approval(a.Confirm); e != nil {
		return nil, e
	}
	if e := valid(a.Repo); e != nil {
		return nil, e
	}
	r, g, e := w.repo(a.Repo)
	if e != nil {
		return nil, e
	}
	if a.Base == "" {
		a.Base = r.Base
	}
	ref, e := g.baseRef(a.Base)
	if e != nil {
		return nil, e
	}
	ref, e = r.fetchRef(g, a.Base, ref)
	if e != nil {
		return nil, e
	}
	if ref == "" {
		return nil, errors.New("请明确登记远端基线，如 origin/main")
	}
	name := strings.TrimPrefix(ref, "refs/remotes/")
	remote, branch, ok := strings.Cut(name, "/")
	if !ok || g.branchName(branch) != nil {
		return nil, errors.New("远端分支无效")
	}
	hash, e := g.remoteHash(remote, false)
	if e != nil {
		return nil, e
	}
	if (a.ExpectedRef != "" && a.ExpectedRef != ref) || (a.ExpectedRemote != "" && a.ExpectedRemote != hash) {
		return nil, errors.New("PLAN_CHANGED 获取目标已变化，请重新核对基线")
	}
	var old fetched
	if e = optional(w.read(fetchFile(a.Repo, a.Base), &old)); e != nil {
		return nil, e
	}
	if old.Origin != "" && (old.Origin != hash || old.Ref != ref) {
		return nil, errors.New("远端地址已变化，请核实绑定")
	}
	prev, e := g.rev(ref)
	if e != nil {
		return nil, e
	}
	temp := "refs/dev-mgmt/fetched/" + token()
	if _, e = g.run("fetch", "--no-write-fetch-head", "--no-tags", "--no-recurse-submodules", "--refmap=", remote, "refs/heads/"+branch+":"+temp); e != nil {
		return nil, e
	}
	sha, e := g.rev(temp)
	if e != nil || sha == "" {
		return nil, errors.New("未得到可用的基线")
	}
	result := fetched{a.Repo, a.Base, ref, hash, sha, now()}
	for _, before := range []string{prev, old.SHA} {
		if before == "" {
			continue
		}
		ok, e := g.ancestor(before, sha)
		if e != nil || !ok {
			return Object{"candidate": result, "previous": before, "recovery_ref": temp}, errors.New("REMOTE_REWRITTEN 远端历史变化，保留原跟踪引用")
		}
	}
	if _, e = g.run("update-ref", ref, sha, prev); e != nil {
		return nil, e
	}
	if e = w.save(fetchFile(a.Repo, a.Base), result); e != nil {
		return result, e
	}
	_, e = g.run("update-ref", "-d", temp, sha)
	return result, e
}

type basePoint struct {
	ref, remoteRef, sha string
	last                fetched
}

var errMissingBase = errors.New("缺少本地基线")

// Use one resolution for the displayed ref and the commit that will be
// checked out. A user-requested fetch pins a local baseline to its upstream
// without switching the original checkout or rebasing any existing task.
func (w *workspace) resolveBase(id string, r repository, g git, base string) (basePoint, error) {
	var b basePoint
	var err error
	b.ref, err = g.baseRef(base)
	if err != nil {
		return b, err
	}
	b.remoteRef, err = r.fetchRef(g, base, b.ref)
	if err != nil {
		return b, err
	}
	if err = optional(w.read(fetchFile(id, base), &b.last)); err != nil {
		return b, err
	}
	pinned := b.last.SHA != "" && strings.HasPrefix(b.ref, "refs/heads/")
	if pinned {
		if b.remoteRef == "" || b.last.Ref != b.remoteRef {
			return b, errors.New("基线绑定变化，请先核对")
		}
		b.ref = b.remoteRef
	}
	b.sha, err = g.rev(b.ref)
	if err != nil {
		return b, err
	}
	if pinned && b.sha != b.last.SHA {
		return b, errors.New("基线与上次获取记录不一致，请核对")
	}
	if b.sha == "" {
		head, err := g.rev("HEAD")
		if err != nil {
			return b, err
		}
		if head != "" || r.Primary != base {
			return b, fmt.Errorf("%w %s，需用户指定或要求同步", errMissingBase, base)
		}
	}
	return b, nil
}

func (w *workspace) baseID(id string, r repository, g git, base string) (string, error) {
	b, err := w.resolveBase(id, r, g, base)
	return b.sha, err
}

type syncArgs struct {
	LocalBase          string `json:"local_base,omitempty"`
	Collaboration      string `json:"collaboration,omitempty"`
	RewriteAuthorized  bool   `json:"rewrite_authorized,omitempty"`
	ImpactAcknowledged bool   `json:"impact_acknowledged,omitempty"`
	Coordinated        bool   `json:"coordinated,omitempty"`
	Plan               string `json:"plan"`
	ParentVersion      string `json:"parent_version"`
	ReplayFrom         string `json:"replay_from"`
	ID                 string `json:"id"`
	Repo               string `json:"repo"`
	BaseID             string `json:"base_id"`
	Strategy           string `json:"strategy"`
	Identity           string `json:"identity"`
	Confirm            bool   `json:"confirm"`
	Shared             bool   `json:"shared"`
}

func gitSync(w *workspace, in syncArgs) (any, error) {
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	t, g, e := w.writer(in.ID, in.Repo, in.Identity)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[in.Repo]
	p, e := w.planSync(t, in, g)
	if e != nil {
		return nil, e
	}
	if in.BaseID != p.Base {
		return nil, errors.New("需要本轮核实的基线 base_id")
	}
	if in.Plan != "" && in.Plan != p.Plan {
		return p, errors.New("PLAN_CHANGED 同步范围已变化，请重新核对")
	}
	if in.Plan == "" {
		if p.Mode == "pending" || p.Mode == "combined" {
			return p, errors.New("来源尚未核实合入，请先用 git sync-plan 确认同步主干的范围")
		}
		if p.Rewritten && in.ReplayFrom != p.Replay {
			return p, errors.New("需核实历史改写并指定实际父提交 replay_from 和同步策略")
		}
		if p.Shared && p.Action == "merge" && in.Strategy == "" {
			return p, errors.New("SHARED_BRANCH 请先用 git sync-plan 确认保留共享历史")
		}
		if p.Action == "rebase" && len(p.Children) > 0 {
			return p, errors.New("需要 git sync-plan 核实下游任务")
		}
	}
	if in.ReplayFrom != "" && in.ReplayFrom != p.Replay {
		return p, errors.New("实际 replay_from 与记录不符")
	}
	if p.Rewrite != nil {
		if e = w.authorizeRewrite(t, g, p, in); e != nil {
			return p, e
		}
	}
	head, sha, strategy := p.Before, p.Base, p.Action
	result := Object{"id": t.ID, "repo": in.Repo, "before": head, "base_id": sha, "branch": tr.Branch, "mode": p.Mode, "plan": p.Plan, "action": strategy}
	if p.LocalBase != "" {
		result["local_base"] = p.LocalBase
		result["remote_checked"] = false
	}
	if len(p.Impact) > 0 {
		result["impact"] = p.Impact
	}
	if p.Rewrite != nil {
		result["rewrite"], result["collaboration"] = p.Rewrite, p.Collaboration
	}
	if strategy == "unchanged" {
		if p.Mode == "pending" && p.Main == "" {
			if included, err := g.ancestor(sha, p.ParentTip); err != nil || included {
				return result, err
			}
		}
		tr.syncedTo(p, "")
		return result, t.save(w)
	}
	if strategy == "merge" && p.checkpoint() {
		if _, code, err := g.exec(nil, "merge-tree", "--write-tree", head, sha); err != nil || code != 0 {
			return result, errors.New("MERGE_REVIEW_REQUIRED 正式目标合并存在冲突或无法试算，请核对父版本和子任务增量，未改动工作树")
		}
	}
	if e = g.overlap(sha); e != nil {
		return nil, e
	}
	ref := "refs/dev-mgmt/before-sync/" + t.ID + "/" + token()
	if _, e = g.run("update-ref", ref, head, ""); e != nil {
		return nil, e
	}
	result["recovery_ref"] = ref
	saved, e := w.protect(g, t.ID, in.Repo, "sync")
	if e != nil {
		return result, e
	}
	if saved.Head != p.Before || saved.Branch != p.Branch || p.checkpoint() && saved.Changes != p.Dirty {
		return result, errors.Join(errors.New("PLAN_CHANGED 同步前的分支或本地改动已变化"), w.restore(g, t.ID, in.Repo, saved, true))
	}
	if p.checkpoint() {
		cp := &syncCheckpoint{Sync: p, Ref: ref}
		cp.Digest = cp.seal(tr)
		tr.PendingSync = cp
		if e = t.save(w); e != nil {
			return result, errors.Join(e, w.restore(g, t.ID, in.Repo, saved, true))
		}
	}
	switch strategy {
	case "ff-only":
		_, e = g.run("merge", "--ff-only", sha)
	case "rebase":
		args := []string{"rebase", "--no-autostash", "--no-update-refs"}
		if p.Replay != "" {
			// Preserve one-to-one ordering, including equivalent patches that
			// become empty. Never move a ref owned by another task.
			merges := "--no-rebase-merges"
			if p.Graph != nil {
				merges = "--rebase-merges=no-rebase-cousins"
			}
			args = append(args, "--merge", "--no-fork-point", merges, "--no-autosquash", "--keep-empty", "--empty=keep", "--reapply-cherry-picks", "--onto", sha, p.Replay)
		} else {
			args = append(args, sha)
		}
		_, e = g.run(args...)
	case "merge":
		_, e = g.run("merge", "--no-autostash", "--no-edit", sha)
	}
	if e != nil {
		return result, fmt.Errorf("同步未完成，保留原提交及恢复记录: %w", e)
	}
	current, e := g.rev("HEAD")
	if e != nil {
		return result, e
	}
	if ok, e := g.ancestor(sha, current); e != nil || !ok {
		return result, errors.New("同步后未包含目标基线")
	}
	if branch, e := g.branch(); e != nil || branch != tr.Branch {
		return result, errors.New("同步后工作树分支异常")
	}
	applied, e := p.appliedAfter(g, current)
	if e != nil {
		return result, e
	}
	if e = w.restore(g, t.ID, in.Repo, saved, false); e != nil {
		return result, e
	}
	tr.PendingSync = nil
	tr.syncedTo(p, applied)
	tr.recordRewrite(p, ref, current)
	if o := tr.Origin; o != nil {
		result["parent_tip"], result["applied_tip"], result["synced_main"] = o.Tip, o.boundary(), o.Main
	}
	result["after"] = current
	result["restored"] = saved.Stash != ""
	if e = t.save(w); e != nil {
		return result, e
	}
	if e = w.save("tasks/"+t.ID+"/sync/"+in.Repo+"/"+token()+".yaml", result); e != nil {
		return result, e
	}
	return result, nil
}

type recoverArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Object   string `json:"object"`
	Confirm  bool   `json:"confirm"`
	Verified string `json:"verified"`
}

// An interrupted adoption may still be on the exact original checkout.
// Only allow that fallback before the task tree exists and before switching.
func (w *workspace) recoveryCheckout(t task, id string, r recovery) (git, error) {
	tr := t.Repos[id]
	if tr == nil || !tr.Adopted || t.State != "creating" || r.Action != "adopt" {
		return w.checkout(t, id, false)
	}
	p, e := w.path("worktrees", "tasks", t.ID, id)
	if e != nil || exists(p) {
		return w.checkout(t, id, false)
	}
	c, e := w.catalog()
	if e != nil {
		return git{}, e
	}
	g, e := w.original(c.Repos[id], false)
	if e != nil {
		return git{}, e
	}
	b, e := g.branch()
	sha, err := g.rev("HEAD")
	if e != nil || err != nil || b != r.Branch || sha != r.Head {
		return git{}, errors.New("原检出在接管中断后已变化，请先核对")
	}
	return g, nil
}

func recoverTask(w *workspace, in recoverArgs) (any, error) {
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary"); e != nil {
		return nil, e
	}
	if t.Repos[in.Repo] == nil {
		return nil, errors.New("未登记该工作树")
	}
	name := recoveryName(t.ID, in.Repo)
	var r recovery
	if e = w.read(name, &r); e != nil {
		return nil, e
	}
	g, e := w.recoveryCheckout(t, in.Repo, r)
	if e != nil {
		return nil, e
	}
	if e = g.idle(); e != nil {
		return nil, e
	}
	if r.Phase == "saving" {
		r.Stash, e = g.pendingStash(r)
		if e != nil {
			return nil, e
		}
		// Stash creation itself may have failed without touching the files.
		if r.Stash == "" {
			sha, headErr := g.rev("HEAD")
			delta, changeErr := g.changes()
			if in.Object != "" || in.Verified == "" || headErr != nil || changeErr != nil || sha != r.Head || delta != r.Changes {
				return nil, errors.New("未发现匹配的保护对象，请核对原提交、改动及暂存区")
			}
		}
	} else if r.Phase != "saved" || r.Stash == "" {
		return nil, errors.New("恢复记录与实际对象不匹配")
	}
	if r.Stash != in.Object {
		return nil, errors.New("恢复记录与实际对象不匹配")
	}
	if r.Stash != "" {
		if sha, e := g.rev(r.Stash); e != nil || sha != r.Stash {
			return nil, errors.New("恢复提交不可用")
		}
	}
	if in.Verified != "" {
		if e = safeText(in.Verified); e != nil {
			return nil, e
		}
		r.Phase = "verified"
		r.Updated = now()
		if e = w.write("tasks/"+t.ID+"/recovery-"+in.Repo+".md", in.Verified); e != nil {
			return nil, e
		}
		return r, w.save(name, r)
	}
	if clean, e := g.clean(false); e != nil || !clean {
		return nil, errors.New("工作树非空，请核实是否已部分恢复")
	}
	head, e := g.rev("HEAD")
	if e != nil {
		return nil, e
	}
	ref := "refs/dev-mgmt/recovery/" + t.ID + "/" + in.Repo
	if prior, e := g.rev(ref); e != nil || prior != "" && prior != r.Stash {
		return nil, errors.New("恢复引用已变化，请核对")
	} else if prior == "" {
		if _, e = g.run("update-ref", ref, r.Stash, ""); e != nil {
			return nil, e
		}
	}
	r.Phase = "saved"
	if e = w.save(name, r); e != nil {
		return nil, e
	}
	if e = w.restore(g, t.ID, in.Repo, r, head == r.Head); e != nil {
		return r, e
	}
	return Object{"restored": true}, nil
}
