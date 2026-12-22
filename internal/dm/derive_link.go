package dm

import (
	"errors"
	"fmt"
	"slices"
)

// Existing depends_on entries can describe a runtime service, a chain of
// reviews, or a local branch. Never infer a destructive relationship.
type legacyLinkArgs struct {
	ID       string `json:"id"`
	Parent   string `json:"from_task"`
	Evidence string `json:"evidence"`
	Plan     string `json:"plan"`
	Confirm  bool   `json:"confirm"`
}

func legacyBase(b, a *taskRepo) bool {
	return a != nil && b.Origin == nil && (b.Base == a.Branch || a.Delivery.PushRemote != "" && b.Base == a.Delivery.PushRemote+"/"+a.Delivery.Source)
}

func linkTask(w *workspace, in legacyLinkArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if !canRoute(t) || t.Parent != "" || t.ID == in.Parent || !slices.Contains(t.Depends, in.Parent) || !allPresent(in.Evidence) || safeObject(in) != nil {
		return nil, errors.New("请核实旧任务及原 depends_on 的代码来源，保留独立运行依赖")
	}
	p, e := w.task(in.Parent)
	if e != nil {
		return nil, e
	}
	descendants, e := w.descendants(t.ID)
	if e != nil || slices.Contains(descendants, p.ID) {
		return nil, errors.New("无法建立无环的派生关系")
	}
	changes := Object{}
	for _, id := range keys(t.Repos) {
		b, a := t.Repos[id], p.Repos[id]
		if !legacyBase(b, a) {
			continue
		}
		if b.Delivery.Target == a.Branch || b.Delivery.Target == a.Delivery.Source || b.Delivery.Source == a.Delivery.Source || !objectID(b.Start) || !objectID(b.Synced) {
			return nil, fmt.Errorf("%s: 请核实独立推送分支及正式目标", id)
		}
		r, g, e := w.repo(id)
		if e != nil {
			return nil, e
		}
		parentHead, e := g.rev("refs/heads/" + a.Branch)
		if e != nil || parentHead == "" || a.Retired {
			return nil, fmt.Errorf("%s: 无法核对父分支", id)
		}
		childHead, e := g.rev("refs/heads/" + b.Branch)
		if e != nil || childHead == "" {
			return nil, fmt.Errorf("%s: 无法核对子分支", id)
		}
		for _, pair := range [][2]string{{b.Start, b.Synced}, {b.Synced, parentHead}, {b.Synced, childHead}} {
			if ok, err := g.ancestor(pair[0], pair[1]); err != nil || !ok {
				return nil, fmt.Errorf("%s: 历史已改写或不属于所选任务，保留原登记", id)
			}
		}
		previous := b.Base
		b.Base = r.Base
		base, e := w.formalBase(id, b, g)
		if e != nil || base == "" || legacyBase(b, a) {
			return nil, fmt.Errorf("%s: 无法核实正式基线", id)
		}
		b.Origin = &taskOrigin{Task: p.ID, Branch: a.Branch, Source: a.Delivery.Source, Version: "linked", Tip: b.Synced, Evidence: in.Evidence}
		changes[id] = Object{"from": previous, "base": b.Base, "base_id": base, "target": b.Delivery.Target, "start": b.Start, "tip": b.Synced, "parent_head": parentHead, "head": childHead}
	}
	if len(changes) == 0 {
		return nil, errors.New("没有匹配的来源分支，不能将运行依赖转为派生关系")
	}
	out := Object{"id": t.ID, "revision": t.Rev, "from_task": p.ID, "parent_revision": p.Rev, "repositories": changes, "evidence": in.Evidence}
	plan := fingerprint(out)
	out["plan"] = plan
	if !in.Confirm {
		return out, nil
	}
	if in.Plan != plan {
		return out, errors.New("PLAN_CHANGED 分支或任务关系已变化")
	}
	t.Parent = p.ID
	t.Depends = slices.DeleteFunc(t.Depends, func(x string) bool { return x == p.ID })
	return t, t.save(w)
}
