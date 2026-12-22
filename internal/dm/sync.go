package dm

import (
	"errors"
	"fmt"
	"slices"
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
	ParentVersion string `json:"parent_version"`
	ReplayFrom    string `json:"replay_from"`
	ID            string `json:"id"`
	Repo          string `json:"repo"`
	BaseID        string `json:"base_id"`
	Strategy      string `json:"strategy"`
	Identity      string `json:"identity"`
	Confirm       bool   `json:"confirm"`
	Shared        bool   `json:"shared"`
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
	r, original, e := w.repo(in.Repo)
	if e != nil {
		return nil, e
	}
	sha, replay, e := w.syncDestination(t, in, r, original, g)
	if e != nil {
		return nil, e
	}
	if sha == "" || sha != in.BaseID {
		return nil, errors.New("需要本轮核实的基线 base_id")
	}
	head, e := g.rev("HEAD")
	if e != nil || head == "" {
		return nil, errors.New("不能同步尚无提交的工作树")
	}
	result := Object{"id": t.ID, "repo": in.Repo, "before": head, "base_id": sha, "branch": tr.Branch}
	if included, e := g.ancestor(sha, head); e != nil {
		return nil, e
	} else if included && (!replay || in.Strategy == "merge") {
		result["action"] = "unchanged"
		tr.syncedTo(in, sha)
		return result, t.save(w)
	}
	if tr.Synced != "" && !replay {
		contains, e := g.ancestor(tr.Synced, sha)
		if e != nil || !contains {
			return nil, errors.New("新基线不包含此前同步版本，请先核对历史")
		}
	}
	strategy := w.Config.Git.Sync
	if v, ok := r.Overrides["git"]["sync_strategy"].(string); ok {
		strategy = v
	}
	if in.Strategy != "" {
		strategy = in.Strategy
	}
	if !slices.Contains([]string{"merge", "rebase"}, strategy) {
		return nil, errors.New("未知同步策略")
	}
	ff, e := g.ancestor(head, sha)
	if e != nil {
		return nil, e
	}
	if ff {
		strategy = "ff-only"
	} else if strategy == "rebase" {
		upstream, e := g.run("for-each-ref", "--format=%(upstream)", "refs/heads/"+tr.Branch)
		if e != nil {
			return nil, e
		}
		tracking, e := g.run("for-each-ref", "--format=%(refname)", "refs/remotes/*/"+tr.Branch)
		if e != nil {
			return nil, e
		}
		if in.Shared || tr.Pushed != "" || tr.Review != "" || upstream != "" || tracking != "" {
			return nil, errors.New("SHARED_BRANCH 已共享分支不自动变基，请确认协作策略")
		}
	}
	if replay && strategy == "merge" {
		// A squash can make both sides appear to add the same file. Check
		// before touching the index or stashing the user's local changes.
		if _, code, err := g.exec(nil, "merge-tree", "--write-tree", head, sha); err != nil || code != 0 {
			return result, errors.New("MERGE_REVIEW_REQUIRED 正式目标合并存在冲突或无法试算，请核对父版本和子任务增量，未改动工作树")
		}
	}
	if e = g.overlap(sha); e != nil {
		return nil, e
	}
	result["action"] = strategy
	ref := "refs/dev-mgmt/before-sync/" + t.ID + "/" + token()
	if _, e = g.run("update-ref", ref, head, ""); e != nil {
		return nil, e
	}
	result["recovery_ref"] = ref
	saved, e := w.protect(g, t.ID, in.Repo, "sync")
	if e != nil {
		return result, e
	}
	switch strategy {
	case "ff-only":
		_, e = g.run("merge", "--ff-only", sha)
	case "rebase":
		args := []string{"rebase", "--no-autostash", "--no-update-refs"}
		if replay {
			args = append(args, "--onto", sha, tr.Origin.Tip)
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
	if e = w.restore(g, t.ID, in.Repo, saved, false); e != nil {
		return result, e
	}
	tr.syncedTo(in, sha)
	result["after"] = current
	result["restored"] = saved.Stash != ""
	if e = t.save(w); e != nil {
		return result, e
	}
	if e = w.save("tasks/"+t.ID+"/sync/"+in.Repo+"/"+token()+".yaml", result); e != nil {
		return result, e
	}
	if snap, e := w.snapshotTask(t); e == nil {
		result["snapshot"] = snap
	} else {
		result["snapshot_error"] = scrub([]byte(e.Error()))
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
