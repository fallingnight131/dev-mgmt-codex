package dm

import "errors"

type retireRemoteArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Account  string `json:"account"`
	Evidence string `json:"evidence"`
	Plan     string `json:"plan"`
	Confirm  bool   `json:"confirm"`
}

// Optional cleanup is always a separate, exact-SHA authorization. Never
// infer permission to delete a remote branch from a local close receipt.
func retireRemote(w *workspace, a retireRemoteArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if !allPresent(a.Account, a.Evidence) || safeObject(a) != nil {
		return nil, errors.New("需要核实账号、远端分支归属、评审及保护状态")
	}
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[a.Repo]
	if t.State != "closed" || tr == nil || !tr.Retired || !objectID(tr.Pushed) {
		return nil, errors.New("仅可清理已结束任务已核实的远端源分支")
	}
	_, g, e := w.repo(a.Repo)
	if e != nil {
		return nil, e
	}
	if e = w.checkBinding(t, a.Repo, g); e != nil {
		return nil, e
	}
	d := tr.Delivery
	if tr.Review != "" && tr.Merged == "" && tr.ReviewState != "closed" {
		return nil, errors.New("仍有未关闭的评审，请保留远端分支")
	}
	all, e := w.tasks()
	if e != nil {
		return nil, e
	}
	for _, other := range all {
		link := other.Repos[a.Repo]
		if other.State == "closed" || link == nil {
			continue
		}
		if link.Delivery.Source == d.Source || link.Delivery.Target == d.Source || link.ReviewTarget == d.Source || link.Base == d.Source || link.Base == d.PushRemote+"/"+d.Source ||
			link.Origin != nil && link.Origin.Task == t.ID && link.Origin.Resolution == "" && link.Origin.Landed == "" && tr.Merged == "" {
			return nil, errors.New("其他任务仍使用远端分支，请保留")
		}
	}
	base, e := w.formalBase(a.Repo, tr, g)
	if e != nil {
		return nil, e
	}
	merged, e := g.ancestor(tr.Pushed, base)
	if e != nil {
		return nil, e
	}
	if !merged {
		backup, err := g.rev("refs/dev-mgmt/finished/" + t.ID + "/" + tr.Pushed)
		if err != nil {
			return nil, err
		}
		if backup != tr.Pushed {
			if tr.Merged == "" {
				return nil, errors.New("无正式交付或本地保留版本")
			}
			if ok, err := g.ancestor(tr.Merged, base); err != nil || !ok {
				return nil, errors.New("合入回执未进入正式目标")
			}
		}
	}
	heads, e := g.remoteBranches(d.PushRemote)
	if e != nil {
		return nil, e
	}
	journal := "tasks/" + t.ID + "/retire/" + a.Repo + "-remote.yaml"
	var prior Object
	if e = optional(w.read(journal, &prior)); e != nil {
		return nil, e
	}
	if heads[d.Source] == "" {
		if prior["state"] == "deleting" && a.Confirm && prior["plan"] == a.Plan {
			prior["state"] = "absent"
			return prior, w.save(journal, prior)
		}
		return Object{"state": "absent", "branch": d.Source}, nil
	}
	if prior != nil && prior["state"] != "deleting" {
		return nil, errors.New("已清理的远端分支再次出现，不得复用原授权")
	}
	if heads[d.Source] != tr.Pushed {
		return nil, errors.New("远端分支已变化，不能删除")
	}
	out := Object{"id": t.ID, "revision": t.Rev, "repo": a.Repo, "remote": d.PushRemote, "remote_hash": tr.Remotes["push"], "branch": d.Source, "head": tr.Pushed, "target_sha": base, "review": tr.Review, "account": a.Account, "evidence": a.Evidence}
	if prior != nil {
		out["previous_attempt"] = prior["attempt"]
	}
	plan := fingerprint(out)
	out["plan"] = plan
	if !a.Confirm {
		return out, nil
	}
	if plan != a.Plan {
		return out, errors.New("PLAN_CHANGED 远端清理范围已变化")
	}
	out["attempt"], out["state"] = token(), "deleting"
	if e = w.save(journal, out); e != nil {
		return nil, e
	}
	ref := "refs/heads/" + d.Source
	if _, e = g.run("push", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+tr.Pushed, d.PushRemote, ":"+ref); e != nil {
		return out, e
	}
	if after, err := g.remoteBranches(d.PushRemote); err != nil || after[d.Source] != "" {
		return out, errors.New("请核实远端清理回执，不能重复删除")
	}
	out["state"] = "removed"
	return out, w.save(journal, out)
}
