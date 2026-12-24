package dm

import (
	"errors"
	"strings"
)

// A lease is available only for a reviewed rewrite of this exact source.
// The live destination is checked separately on every plan and execution.
func (b branchRewrite) verify(g git, tr *taskRepo, id, head string) error {
	d, s := tr.Delivery, b.Scope
	if s.Remote != d.PushRemote || s.Branch != d.Source || s.Binding == "" || s.Binding != tr.Remotes["push"] ||
		!objectID(s.Expected) || tr.Pushed != "" && tr.Pushed != s.Expected || tr.Merged != "" || tr.ReviewState == "merged" ||
		!objectID(b.Before) || !objectID(b.After) || !strings.HasPrefix(b.Ref, "refs/dev-mgmt/before-sync/"+id+"/") {
		return errors.New("变基记录与远端绑定、评审或原推送版本不符")
	}
	saved, err := g.rev(b.Ref)
	if err != nil || saved != b.Before {
		return errors.New("原历史恢复引用已变化，停止改写")
	}
	if ok, err := g.ancestor(s.Expected, saved); err != nil || !ok {
		return errors.New("恢复引用未包含原推送版本")
	}
	if ok, err := g.ancestor(b.After, head); err != nil || !ok {
		return errors.New("本地历史不再包含已核实的变基结果")
	}
	return nil
}

type leasePlan struct {
	Rewrite    branchRewrite `json:"rewrite" yaml:"rewrite"`
	Revision   int           `json:"revision" yaml:"revision"`
	Review     string        `json:"review,omitempty" yaml:"review,omitempty"`
	State      string        `json:"review_state,omitempty" yaml:"review_state,omitempty"`
	Replaced   string        `json:"replaced_commits" yaml:"replaced_commits"`
	Impact     []syncImpact  `json:"impact,omitempty" yaml:"impact,omitempty"`
	Coordinate bool          `json:"needs_coordination" yaml:"needs_coordination"`
}

func (w *workspace) planLease(g git, t task, repo, before, head string) (*leasePlan, error) {
	tr := t.Repos[repo]
	if tr.Rewrite == nil || before != tr.Rewrite.Scope.Expected {
		return nil, errors.New("远端源分支出现未登记更新或缺少已核实的变基记录，停止推送")
	}
	if err := tr.Rewrite.verify(g, tr, t.ID, head); err != nil {
		return nil, err
	}
	all, err := w.tasks()
	if err != nil {
		return nil, err
	}
	for _, other := range all {
		x := other.Repos[repo]
		if x != nil && other.ID != t.ID && other.State != "closed" && !x.Retired &&
			x.Remotes["push"] == tr.Remotes["push"] && x.Delivery.Source == tr.Delivery.Source {
			return nil, errors.New("其他任务也在向同一远端源分支交付，不能强推")
		}
	}
	impact := syncPlan{ID: t.ID, Repo: repo}
	if err = impact.downstream(all, g, t); err != nil {
		return nil, err
	}
	replaced, err := g.run("rev-list", "--count", head+".."+before)
	if err != nil {
		return nil, err
	}
	return &leasePlan{Rewrite: *tr.Rewrite, Revision: t.Rev, Review: tr.Review, State: tr.ReviewState,
		Replaced: replaced, Impact: impact.Impact, Coordinate: tr.Rewrite.Collaboration != "solo" || len(impact.Published) > 0}, nil
}

func (p leasePlan) authorize(in pushArgs) error {
	if in.ForceWithLease != p.Rewrite.Scope.Expected {
		return errors.New("LEASE_AUTHORIZATION_REQUIRED 需用户单独明确授权本次安全强推，force_with_lease 必须是计划中的完整远端旧提交号")
	}
	if len(p.Impact) > 0 && !in.ImpactAcknowledged {
		return errors.New("DEPENDENCY_REVIEW_REQUIRED 请核实本次强推的下游影响")
	}
	if p.Coordinate && !in.Coordinated {
		return errors.New("COORDINATION_REQUIRED 请确认已与协作者和已共享的下游任务协调")
	}
	return nil
}

// An earlier explicit fetch of the source must not make the next authorized
// fetch mistake our own verified replacement for an unknown remote rewrite.
// Do not mint a fetch receipt where none existed or change unrelated refs.
func (w *workspace) refreshSource(g git, repo string, tr *taskRepo, head string) error {
	s := tr.Rewrite.Scope
	base := s.Remote + "/" + s.Branch
	path := fetchFile(repo, base)
	var old fetched
	if err := optional(w.read(path, &old)); err != nil {
		return err
	}
	if old.SHA == "" || old.SHA == head || old.Ref != "refs/remotes/"+base || old.Origin != s.Binding {
		return nil
	}
	if ok, err := g.ancestor(old.SHA, s.Expected); err != nil || !ok {
		return nil // Leave unexpected history for git fetch to flag.
	}
	current, err := g.rev(old.Ref)
	if err != nil || current != head {
		return err
	}
	old.SHA, old.At = head, now()
	return w.save(path, old)
}
