package dm

import (
	"errors"
	"fmt"
	"strings"
)

type dependencyArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Action   string `json:"action"`
	Evidence string `json:"evidence"`
	Plan     string `json:"plan"`
	Confirm  bool   `json:"confirm"`
}

// A task can be closed locally while the platform review remains open.
// An ancestor in the actual destination is stronger evidence than a task flag.
func (w *workspace) landed(id string, tr *taskRepo, g git, base string) (bool, error) {
	o := tr.Origin
	if o == nil || o.Resolution != "" {
		return true, nil
	}
	return w.sourceLanded(id, tr, g, base)
}

func (w *workspace) sourceLanded(id string, tr *taskRepo, g git, base string) (bool, error) {
	o := tr.Origin
	if !objectID(base) || !objectID(o.Tip) {
		return false, errors.New("缺少正式目标或来源版本")
	}
	if o.Landed != "" {
		return g.ancestor(o.Landed, base)
	}
	if included, e := g.ancestor(o.Tip, base); e != nil || included {
		return included, e
	}
	parent, e := w.task(o.Task)
	if e != nil {
		return false, e
	}
	a := parent.Repos[id]
	if a == nil || a.Delivery.Target != tr.Delivery.Target || a.Remotes["target"] != tr.Remotes["target"] {
		return false, nil
	}
	if a.Merged != "" {
		contains := a.Pushed == o.Tip
		if !contains {
			contains, e = g.ancestor(o.Tip, a.Pushed)
			if e != nil {
				return false, e
			}
		}
		if contains {
			if yes, e := g.ancestor(a.Merged, base); yes || e != nil {
				return yes, e
			}
		}
	}
	// A later delivery may have replaced the pointer after a squash.
	// Only a receipt covering this exact dependency and destination counts.
	if a.Remotes["target"] == "" {
		return false, nil
	}
	history, e := w.reviewEvents(o.Task, id)
	if e != nil {
		return false, e
	}
	for _, r := range history {
		if r.State != "merged" || r.Target != tr.Delivery.Target || r.TargetHash != tr.Remotes["target"] || r.Source != a.Delivery.Source || !objectID(r.Merged) || !objectID(r.Head) {
			continue
		}
		if r.Head != o.Tip {
			if yes, err := g.ancestor(o.Tip, r.Head); err != nil || !yes {
				continue
			}
		}
		if yes, err := g.ancestor(r.Merged, base); err == nil && yes {
			return true, nil
		}
	}
	return false, nil
}

// Keep a local primary's fetch receipt keyed by its configured name. For a
// fork, only the actual target remote can supply the formal baseline.
func (tr *taskRepo) formalName(r repository) string {
	d := tr.Delivery
	if d.TargetRemote == "" || tr.Base == d.Target && d.TargetRemote == r.Remote && r.Primary == d.Target {
		return d.Target
	}
	return d.TargetRemote + "/" + d.Target
}

func (w *workspace) formalBase(id string, tr *taskRepo, g git) (string, error) {
	r, _, e := w.repo(id)
	if e != nil {
		return "", e
	}
	return w.targetBase(id, tr, r, g)
}

func (w *workspace) targetBase(id string, tr *taskRepo, r repository, g git) (string, error) {
	if expected := tr.Remotes["target"]; expected != "" {
		if actual, err := g.remoteHash(tr.Delivery.TargetRemote, false); err != nil || actual != expected {
			return "", errors.New("正式目标远端绑定已变化，请先核实")
		}
	}
	return w.baseID(id, r, g, tr.formalName(r))
}

func (w *workspace) deliveryReady(t task, id string, g git) error {
	tr := t.Repos[id]
	if tr.Origin == nil || tr.Origin.Resolution != "" {
		return nil
	}
	base, e := w.formalBase(id, tr, g)
	if e != nil {
		return e
	}
	ready, e := w.landed(id, tr, g, base)
	if e != nil {
		return e
	}
	if !ready {
		return fmt.Errorf("依赖 %s 尚未核实合入，可推送自己的分支或创建草稿", tr.Origin.Task)
	}
	if tr.Origin.Landed == "" {
		if contains, err := g.ancestor(tr.Origin.boundary(), base); err != nil || !contains {
			return errors.New("父提交已改写，请先核对差异并同步正式目标")
		}
	}
	return nil
}

func (w *workspace) sourceHead(p task, id string, g git) (string, error) {
	tr := p.Repos[id]
	if tr == nil {
		return "", errors.New("来源仓库记录缺失")
	}
	if tr.Retired {
		var r retire
		if e := w.read("tasks/"+p.ID+"/retire/"+id+".yaml", &r); e != nil || r.Branch != tr.Branch || !objectID(r.Head) {
			return "", errors.New("未核实来源的最后版本")
		}
		return r.Head, nil
	}
	head, e := g.rev("refs/heads/" + tr.Branch)
	if e != nil || head == "" || tr.Parked != "" && head != tr.Parked {
		return "", errors.New("来源分支异常，需核对登记版本")
	}
	return head, nil
}

// Only a deliberate, reviewable decision can widen a child's delivery scope.
// The parent relation stays intact for historical queries.
func taskDependency(w *workspace, a dependencyArgs) (any, error) {
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary"); e != nil {
		return nil, e
	}
	g, e := w.checkout(t, a.Repo, false)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[a.Repo]
	o := tr.Origin
	if o == nil {
		return nil, errors.New("该仓库没有派生版本")
	}
	p, e := w.task(o.Task)
	if e != nil {
		return nil, e
	}
	parent := p.Repos[a.Repo]
	if parent == nil {
		return nil, errors.New("来源仓库记录缺失")
	}
	head, e := g.rev("HEAD")
	if e != nil {
		return nil, e
	}
	r, _, e := w.repo(a.Repo)
	if e != nil {
		return nil, e
	}
	base, e := w.targetBase(a.Repo, tr, r, g)
	if e != nil {
		return nil, e
	}
	landed, e := w.landed(a.Repo, tr, g, base)
	if e != nil {
		return nil, e
	}
	latest, err := w.sourceHead(p, a.Repo, g)
	if err != nil && a.Action == "inherit" {
		return nil, err
	}
	others, e := w.descendants(p.ID)
	if e != nil {
		return nil, e
	}
	out := Object{"id": t.ID, "revision": t.Rev, "repo": a.Repo, "origin": o, "start": tr.Start, "parent_revision": p.Rev, "parent_head": latest, "parent_pushed": parent.Pushed, "parent_issues": p.Issues, "parent_descendants": others, "parent_review": parent.Review, "parent_state": p.State, "head": head, "target": tr.Delivery.Target, "target_sha": base, "review_target": tr.ReviewTarget, "satisfied": landed}
	out["applied_tip"], out["synced_main"] = o.boundary(), o.Main
	out["fetch_base"] = tr.formalName(r)
	out["pending_sync"] = tr.PendingSync != nil
	if !landed && latest != "" && latest != o.Tip {
		// A moved parent is not an instruction to change the child's base.
		// Keep its original boundary for an explicit, separate restack.
		if contains, err := g.ancestor(o.Tip, latest); err != nil {
			out["parent_history_unknown"] = true
		} else if !contains {
			if older, err := g.ancestor(latest, o.Tip); err == nil && !older {
				out["parent_history_changed"] = true
				out["needs_reconcile"] = true
			} else {
				out["parent_history_unknown"] = true
			}
		}
	}
	if landed && o.Landed == "" && o.Resolution == "" {
		included, err := g.ancestor(o.boundary(), base)
		if err != nil {
			return nil, err
		}
		out["needs_reconcile"] = !included
	}
	if a.Action == "" || a.Action == "status" {
		return out, nil
	}
	if e = w.require("primary"); e != nil {
		return nil, e
	}
	if tr.PendingSync != nil || parent.PendingSync != nil {
		return out, errSyncPending
	}
	if a.Evidence == "" || safeText(a.Evidence) != nil || tr.Merged != "" || !canRoute(t) || o.Resolution != "" {
		return out, errors.New("请核实未交付任务及脱敏后的范围、验证和用户决定")
	}
	contains, e := g.ancestor(o.boundary(), head)
	if e != nil {
		return out, e
	}
	switch a.Action {
	case "inherit":
		if !contains || latest == "" {
			return out, errors.New("子任务未包含来源版本")
		}
		if o.Applied != "" && latest != o.Tip {
			return out, errors.New("来源有新提交，先复核变基版本与新增范围")
		}
		if ok, err := g.ancestor(o.Tip, latest); err != nil || !ok {
			return out, errors.New("来源历史已变化，先复核实际交接范围")
		}
		if ok, err := g.ancestor(latest, head); err != nil || !ok && latest != o.Tip {
			return out, errors.New("来源有新提交，先核对补入范围")
		}
		if parent.Pushed != "" && parent.Pushed != latest && parent.Pushed != o.Tip {
			if ok, err := g.ancestor(parent.Pushed, head); err != nil || !ok {
				return out, errors.New("仍有未纳入的父任务推送版本")
			}
		}
		if !parent.Retired && parent.Parked == "" {
			pg, err := w.checkout(p, a.Repo, false)
			if err != nil {
				return out, err
			}
			if clean, err := pg.clean(true); err != nil || !clean {
				return out, errors.New("来源仍有未处理的本地文件")
			}
		}
	case "independent":
		if original, err := g.ancestor(o.Tip, head); err != nil || original || contains {
			return out, errors.New("子分支仍包含原提交或其变基版本，请先单独剥离并验证")
		}
		if ok, err := g.ancestor(base, head); err != nil || !ok {
			return out, errors.New("请先基于正式目标复核独立提交")
		}
	default:
		return out, errors.New("未知依赖处置")
	}
	out["action"], out["evidence"] = a.Action, a.Evidence
	plan := fingerprint(out)
	out["plan"] = plan
	if !a.Confirm {
		return out, nil
	}
	if plan != a.Plan {
		return out, errors.New("PLAN_CHANGED 依赖范围已变化")
	}
	o.Resolution, o.Evidence = a.Action, a.Evidence
	if a.Action == "independent" {
		tr.Synced = base
	} else {
		// In a combined delivery A is now part of the change. Future syncs
		// compare with the common formal base, not the inherited tip.
		common, err := g.run("merge-base", base, head)
		if err != nil || !objectID(common) {
			return out, errors.New("无法核实共同交付基线")
		}
		o.Tip, tr.Synced = latest, common
	}
	return t, t.save(w)
}

// Someone may have fetched or merged the parent outside this CLI. Do
// not classify those extra parent commits as part of the child's own work.
func (w *workspace) checkSourceRange(id string, tr *taskRepo, g git, head string) error {
	o := tr.Origin
	if o == nil {
		return nil
	}
	if o.Landed != "" {
		if ok, err := g.ancestor(o.Landed, head); err != nil || !ok {
			return errors.New("正式同步边界已变化，请核实实际版本")
		}
		return nil
	}
	if o.Resolution == "independent" {
		return nil
	}
	p, e := w.task(o.Task)
	if e != nil {
		return e
	}
	latest, e := w.sourceHead(p, id, g)
	if e != nil {
		return nil // A's branch need not exist for B to publish.
	}
	return o.checkParentRange(g, head, latest)
}

func (o *taskOrigin) checkParentRange(g git, head, latest string) error {
	if latest == "" || latest == o.Tip {
		return nil
	}
	if ref, err := g.rev(latest); err != nil || ref == "" {
		return err
	}
	common, e := g.run("merge-base", "--all", head, latest)
	if e != nil {
		return errors.New("请核实与父任务的共同提交")
	}
	for _, sha := range strings.Fields(common) {
		if ok, err := g.ancestor(sha, o.Tip); err != nil || !ok {
			// The parent may have incorporated the same formal base as B.
			if o.Main != "" {
				if known, err := g.ancestor(sha, o.Main); err == nil && known {
					continue
				}
			}
			return errors.New("存在未登记的父任务增量，请先核实 parent_version 或独立交付范围")
		}
	}
	return nil
}

// Account for *inherited* commits that aren't on the push remote. A new B
// branch can publish an unpushed A even when its own diff is only one file.
func inheritedPush(g git, tr *taskRepo, heads map[string]string, head string, out Object) error {
	o := tr.Origin
	if o == nil {
		return nil
	}
	if o.Resolution == "independent" {
		if ok, err := g.ancestor(tr.Synced, head); err != nil || !ok {
			return errors.New("独立交付基线已变化")
		}
		if o.Applied != "" {
			if known, err := g.rev(o.Tip); err != nil {
				return err
			} else if known != "" {
				present, err := g.ancestor(o.Tip, head)
				landed, e := g.ancestor(o.Tip, tr.Synced)
				if err != nil || e != nil || present && !landed {
					return errors.New("已剥离的原始父提交再次出现，请复核交付范围")
				}
			}
		}
	}
	if o.Landed != "" || o.Resolution == "independent" {
		if ref, err := g.rev(o.boundary()); err == nil && ref == "" {
			return nil
		}
	}
	boundary := o.boundary()
	contains, e := g.ancestor(boundary, head)
	if e != nil || (!contains && o.Resolution != "independent" && o.Landed == "") {
		return errors.New("来源边界已变化，请核对同步或独立交付记录")
	}
	if !contains {
		return nil
	}
	if o.Resolution == "independent" {
		if ok, err := g.ancestor(boundary, tr.Synced); err != nil || !ok {
			return errors.New("已剥离的来源提交再次出现，需重新核对交付范围")
		}
	}
	out["from_task"], out["parent_tip"], out["applied_tip"] = o.Task, o.Tip, boundary
	args := []string{"log", "--no-show-signature", "--format=%H%x00%s", boundary}
	for _, ref := range []string{tr.Delivery.Source, o.Source, tr.Delivery.Target} {
		sha := heads[ref]
		if sha == "" {
			continue
		}
		if sha == boundary {
			return nil
		}
		if known, e := g.rev(sha); e != nil {
			return e
		} else if known != "" {
			args = append(args, "^"+known)
		}
	}
	changes, e := g.run(args...)
	if e != nil {
		return e
	}
	if strings.Contains(changes, "\x00dev-mgmt: local preview only") || safeText(changes) != nil {
		return errors.New("来源包含临时快照或敏感内容")
	}
	if changes != "" {
		out["inherited_commits"] = strings.ReplaceAll(changes, "\x00", " ")
	}
	return nil
}
