package dm

import "errors"

// Record actual repository lineage, not every task that happens to depend on
// the same service. The current child tips are part of both approval plans.
type syncImpact struct {
	ID       string `json:"id" yaml:"id"`
	Parent   string `json:"from_task" yaml:"from_task"`
	Relation string `json:"relation" yaml:"relation"`
	Branch   string `json:"branch" yaml:"branch"`
	State    string `json:"state" yaml:"state"`
	Head     string `json:"head" yaml:"head"`
	Tip      string `json:"parent_tip" yaml:"parent_tip"`
	Applied  string `json:"applied_tip" yaml:"applied_tip"`
	Shared   bool   `json:"shared" yaml:"shared"`
	Pushed   string `json:"pushed,omitempty" yaml:"pushed,omitempty"`
	Review   string `json:"review,omitempty" yaml:"review,omitempty"`
	Target   string `json:"review_target,omitempty" yaml:"review_target,omitempty"`
	Pending  bool   `json:"pending_sync,omitempty" yaml:"pending_sync,omitempty"`
	Revision int    `json:"revision" yaml:"revision"`
}

func (p *syncPlan) downstream(all []task, g git, t task) error {
	byParent := map[string][]task{}
	source := t.Repos[p.Repo].Delivery.Source
	for _, child := range all {
		r := child.Repos[p.Repo]
		if r == nil {
			continue
		}
		if o := r.Origin; o != nil && o.Resolution != "independent" && o.Landed == "" {
			byParent[o.Task] = append(byParent[o.Task], child)
		} else if child.ID != t.ID && (legacyBase(r, t.Repos[p.Repo]) ||
			source != "" && (r.ReviewTarget == source || r.Delivery.Target == source)) {
			byParent[t.ID] = append(byParent[t.ID], child)
		}
	}
	// Follow closed intermediates too. Their open children may still be
	// publishing this task's commits. Never visit another checkout to write.
	queue := []string{t.ID}
	seen := map[string]bool{t.ID: true}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, child := range byParent[current] {
			if seen[child.ID] {
				return errors.New("派生任务关系存在环或重复编号")
			}
			seen[child.ID] = true
			queue = append(queue, child.ID)
			r := child.Repos[p.Repo]
			if child.State == "closed" || r.Retired {
				continue
			}
			shared, err := g.sharedBranch(r)
			if err != nil {
				return err
			}
			head, err := g.rev("refs/heads/" + r.Branch)
			if err != nil {
				return err
			}
			info := syncImpact{ID: child.ID, Parent: current, Branch: r.Branch, Head: head,
				State: child.State, Shared: shared, Pushed: r.Pushed, Review: r.Review, Target: r.ReviewTarget,
				Pending: r.PendingSync != nil, Revision: child.Rev, Relation: "target"}
			if o := r.Origin; o != nil && o.Task == current && o.Resolution != "independent" && o.Landed == "" {
				info.Relation = "derived"
				info.Tip, info.Applied = o.Tip, o.boundary()
			} else if legacyBase(r, t.Repos[p.Repo]) {
				info.Relation, info.Tip, info.Applied = "legacy_base", r.Start, r.Start
			}
			p.Impact = append(p.Impact, info)
			p.Children = append(p.Children, child.ID)
			if shared {
				p.Published = append(p.Published, child.ID)
			}
		}
	}
	p.Shared = p.Shared || len(p.Published) > 0
	return nil
}

func (p syncPlan) preferReplay() bool {
	return p.Collaboration == "solo" && len(p.Published) == 0 && p.Recommended == "rebase"
}

func (p syncPlan) checkpoint() bool {
	return p.LocalBase != "" || p.Mode != "baseline" || p.Shared && (p.Action == "merge" || p.Action == "rebase")
}

// A local rewrite records what it replaced. It never grants push authority.
// An empty expected value means that no existing remote branch can be leased.
type rewriteScope struct {
	Remote   string `json:"remote" yaml:"remote"`
	Branch   string `json:"source_branch" yaml:"source_branch"`
	Expected string `json:"expected_remote" yaml:"expected_remote"`
	Binding  string `json:"remote_hash" yaml:"remote_hash"`
}

type branchRewrite struct {
	Scope         rewriteScope `json:"scope" yaml:"scope"`
	Before        string       `json:"before" yaml:"before"`
	After         string       `json:"after" yaml:"after"`
	Ref           string       `json:"recovery_ref" yaml:"recovery_ref"`
	Plan          string       `json:"sync_plan" yaml:"sync_plan"`
	Collaboration string       `json:"collaboration" yaml:"collaboration"`
}

func (p *syncPlan) planRewrite(g git, tr *taskRepo) error {
	if tr.Merged != "" || tr.ReviewState == "merged" {
		return errors.New("已合入的分支不能改写，请核对后续开发基线")
	}
	d := tr.Delivery
	scope := rewriteScope{Remote: d.PushRemote, Branch: d.Source, Expected: tr.Pushed, Binding: tr.Remotes["push"]}
	if prior := tr.Rewrite; prior != nil {
		if err := prior.verify(g, tr, p.ID, p.Before); err != nil {
			return err
		}
		scope = prior.Scope
	} else {
		if scope.Expected == "" && scope.Binding != "" {
			// Adopted branches may have a tracking ref but no plugin receipt.
			// Validate it against both the local history and the live server.
			old, err := g.rev("refs/remotes/" + d.PushRemote + "/" + d.Source)
			if err != nil {
				return err
			}
			scope.Expected = old
		}
		if scope.Expected != "" {
			if !objectID(scope.Expected) {
				return errors.New("推送版本不是完整提交号")
			}
			if ok, err := g.ancestor(scope.Expected, p.Before); err != nil || !ok {
				return errors.New("当前历史未包含原推送版本，请先核对分支来源")
			}
		}
	}
	p.Rewrite = &scope
	return nil
}

func (w *workspace) authorizeRewrite(t task, g git, p syncPlan, in syncArgs) error {
	if p.LocalBase != "" && in.Strategy == "rebase" && in.Plan != "" {
		// Explicitly requested local history only. Future publication is a
		// separate operation including fresh remote and downstream checks.
		return nil
	}
	if in.Plan == "" || !in.RewriteAuthorized {
		return errors.New("REWRITE_AUTHORIZATION_REQUIRED 请先确认本次共享分支变基计划，不包含强推授权")
	}
	if len(p.Impact) > 0 && !in.ImpactAcknowledged {
		return errors.New("DEPENDENCY_REVIEW_REQUIRED 请确认下游影响，下游分支保持原位")
	}
	if (p.Collaboration == "team" || len(p.Published) > 0) && !in.Coordinated {
		return errors.New("COORDINATION_REQUIRED 请先确认已与协作者或已共享的下游任务协调")
	}
	scope := p.Rewrite
	if p.LocalBase != "" || scope.Expected == "" {
		return nil
	}
	if err := w.checkBinding(t, p.Repo, g); err != nil {
		return err
	}
	heads, err := g.remoteBranches(scope.Remote)
	if err != nil || heads[scope.Branch] != scope.Expected {
		return errors.New("REMOTE_CHANGED 远端源分支已变化、已删除或无法核实，未变基")
	}
	return nil
}

func (tr *taskRepo) recordRewrite(p syncPlan, ref, head string) {
	if p.Rewrite == nil || p.Rewrite.Expected == "" {
		return
	}
	// Several local rebases may precede one push. Preserve the original
	// pre-rewrite ref containing the actual remote tip across all of them.
	before := p.Before
	if prior := tr.Rewrite; prior != nil {
		before, ref = prior.Before, prior.Ref
	}
	tr.Rewrite = &branchRewrite{Scope: *p.Rewrite, Before: before, After: head, Ref: ref, Plan: p.Plan, Collaboration: p.Collaboration}
}
