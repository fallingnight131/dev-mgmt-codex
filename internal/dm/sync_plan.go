package dm

import (
	"errors"
	"slices"
)

type syncPlan struct {
	LocalBase     string        `json:"local_base,omitempty" yaml:"local_base,omitempty"`
	Graph         *replayGraph  `json:"graph,omitempty" yaml:"graph,omitempty"`
	PublishRisk   string        `json:"publish_risk,omitempty" yaml:"publish_risk,omitempty"`
	ID            string        `json:"id" yaml:"id"`
	Repo          string        `json:"repo" yaml:"repo"`
	Branch        string        `json:"branch" yaml:"branch"`
	Before        string        `json:"before" yaml:"before"`
	Base          string        `json:"base_id" yaml:"base_id"`
	Target        string        `json:"target" yaml:"target"`
	FetchBase     string        `json:"fetch_base,omitempty" yaml:"fetch_base,omitempty"`
	Dirty         string        `json:"local_changes,omitempty" yaml:"local_changes,omitempty"`
	Mode          string        `json:"mode" yaml:"mode"`
	Source        string        `json:"from_task,omitempty" yaml:"from_task,omitempty"`
	ParentTip     string        `json:"parent_tip,omitempty" yaml:"parent_tip,omitempty"`
	Applied       string        `json:"applied_tip,omitempty" yaml:"applied_tip,omitempty"`
	Main          string        `json:"synced_main,omitempty" yaml:"synced_main,omitempty"`
	ParentHead    string        `json:"parent_head,omitempty" yaml:"parent_head,omitempty"`
	ParentState   string        `json:"parent_state,omitempty" yaml:"parent_state,omitempty"`
	ParentPushed  string        `json:"parent_pushed,omitempty" yaml:"parent_pushed,omitempty"`
	ParentShared  bool          `json:"parent_shared,omitempty" yaml:"parent_shared,omitempty"`
	Collaboration string        `json:"collaboration,omitempty" yaml:"collaboration,omitempty"`
	Recommended   string        `json:"recommended,omitempty" yaml:"recommended,omitempty"`
	Pushed        string        `json:"pushed,omitempty" yaml:"pushed,omitempty"`
	Review        string        `json:"review,omitempty" yaml:"review,omitempty"`
	ReviewState   string        `json:"review_state,omitempty" yaml:"review_state,omitempty"`
	Impact        []syncImpact  `json:"impact,omitempty" yaml:"impact,omitempty"`
	Rewrite       *rewriteScope `json:"rewrite,omitempty" yaml:"rewrite,omitempty"`
	Shared        bool          `json:"shared" yaml:"shared"`
	Children      []string      `json:"downstream,omitempty" yaml:"downstream,omitempty"`
	Published     []string      `json:"shared_downstream,omitempty" yaml:"shared_downstream,omitempty"`
	Order         []string      `json:"suggested_order" yaml:"suggested_order"`
	Action        string        `json:"action" yaml:"action"`
	Reason        string        `json:"reason" yaml:"reason"`
	Rewritten     bool          `json:"rewritten,omitempty" yaml:"rewritten,omitempty"`
	Replay        string        `json:"replay_from,omitempty" yaml:"replay_from,omitempty"`
	Count         int           `json:"replay_count,omitempty" yaml:"replay_count,omitempty"`
	Inherited     int           `json:"inherited_count,omitempty" yaml:"inherited_count,omitempty"`
	Plan          string        `json:"plan" yaml:"plan"`
}

func gitSyncPlan(w *workspace, in syncArgs) (any, error) {
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary"); e != nil {
		return nil, e
	}
	g, e := w.checkout(t, in.Repo, false)
	if e != nil {
		return nil, e
	}
	if e = g.idle(); e != nil {
		return nil, e
	}
	return w.planSync(t, in, g)
}

func (g git) sharedBranch(tr *taskRepo) (bool, error) {
	if tr.Pushed != "" || tr.Review != "" || tr.Rewrite != nil {
		return true, nil
	}
	u, e := g.run("for-each-ref", "--format=%(upstream)", "refs/heads/"+tr.Branch)
	if e != nil || u != "" {
		return u != "", e
	}
	args := []string{"for-each-ref", "--format=%(refname)", "refs/remotes/*/" + tr.Branch}
	if name := tr.Delivery.Source; name != "" && name != tr.Branch {
		args = append(args, "refs/remotes/*/"+name)
	}
	tracking, e := g.run(args...)
	return tracking != "", e
}

// Suggest ownership order only. No command here writes a sibling's branch,
// even if every involved branch is still private.
func (p *syncPlan) relationships(w *workspace, g git, t task) error {
	all, e := w.tasks()
	if e != nil {
		return e
	}
	p.Order = []string{t.ID}
	for _, other := range all {
		x := other.Repos[p.Repo]
		if x == nil || other.ID != p.Source {
			continue
		}
		p.ParentState, p.ParentPushed = other.State, x.Pushed
		if other.State == "closed" || x.Retired {
			continue
		}
		if x.PendingSync != nil {
			return errSyncPending
		}
		p.ParentHead, e = w.sourceHead(other, p.Repo, g)
		if e != nil {
			return e
		}
		p.ParentShared, e = g.sharedBranch(x)
		if e != nil {
			return e
		}
		if p.Mode == "pending" && !p.ParentShared && !p.Shared && p.ParentHead == p.ParentTip &&
			x.Parked == "" && (other.State == "developing" || other.State == "ready") &&
			x.Delivery.Target == p.Target && x.Remotes["target"] == t.Repos[p.Repo].Remotes["target"] {
			p.Order = []string{other.ID, t.ID}
		}
	}
	return p.downstream(all, g, t)
}

func (w *workspace) planSync(t task, in syncArgs, g git) (syncPlan, error) {
	tr := t.Repos[in.Repo]
	if tr.PendingSync != nil {
		return syncPlan{}, errSyncPending
	}
	p := syncPlan{ID: t.ID, Repo: in.Repo, Branch: tr.Branch, Target: tr.Delivery.Target,
		Collaboration: in.Collaboration, Pushed: tr.Pushed, Review: tr.Review, ReviewState: tr.ReviewState}
	if !slices.Contains([]string{"", "unknown", "solo", "team"}, in.Collaboration) {
		return p, errors.New("协作方式请选择 solo、team 或 unknown")
	}
	r, original, e := w.repo(in.Repo)
	if e != nil {
		return p, e
	}
	if in.LocalBase != "" {
		if in.ParentVersion != "" {
			return p, errors.New("请选择本地基线或父版本之一")
		}
		p.LocalBase = in.LocalBase
	} else if in.ParentVersion == "" {
		p.FetchBase = tr.Base
		if tr.Origin != nil {
			p.FetchBase = tr.formalName(r)
		}
	}
	p.Before, e = g.rev("HEAD")
	if e != nil || p.Before == "" {
		return p, errors.New("不能同步尚无提交的工作树")
	}
	if e = w.syncDestination(t, in, r, original, g, &p); e != nil {
		return p, e
	}
	if !objectID(p.Base) || in.BaseID != "" && in.BaseID != p.Base {
		return p, errors.New("需要本轮核实的基线 base_id")
	}
	configured := w.Config.Git.Sync
	if v, ok := r.Overrides["git"]["sync_strategy"].(string); ok {
		configured = v
	}
	p.Recommended, p.Action = configured, configured
	if in.Strategy != "" {
		p.Action = in.Strategy
	}
	if !slices.Contains([]string{"merge", "rebase"}, p.Action) {
		return p, errors.New("未知同步策略")
	}
	p.Shared, e = g.sharedBranch(tr)
	if e != nil {
		return p, e
	}
	p.Shared = p.Shared || in.Shared || in.Collaboration == "team"
	if e = p.relationships(w, g, t); e != nil {
		return p, e
	}
	if p.Mode == "pending" || p.Mode == "combined" {
		if e = tr.Origin.checkParentRange(g, p.Before, p.ParentHead); e != nil {
			return p, e
		}
	}
	if e = p.choose(g, tr, in); e != nil {
		return p, e
	}
	if p.Action != "rebase" {
		p.Order = []string{p.ID}
	}
	if p.Action == "unchanged" || p.Action == "ff-only" {
		p.Recommended = p.Action
	}
	if p.checkpoint() && p.Action != "unchanged" {
		if clean, err := g.clean(false); err != nil {
			return p, err
		} else if !clean {
			p.Dirty, e = g.changes()
			if e != nil {
				return p, e
			}
		}
	}
	// Guard a user-approved operation against changed inputs, including a
	// newly published branch or newly created dependent task.
	p.Plan = fingerprint([]any{p, t.Rev, tr, in.ParentVersion, in.Identity, in.Strategy, in.Shared, configured, w.Root})
	return p, nil
}

func (p *syncPlan) choose(g git, tr *taskRepo, in syncArgs) error {
	included, e := g.ancestor(p.Base, p.Before)
	if e != nil {
		return e
	}
	keepPrefix := in.Strategy == "merge" || p.Shared && in.Strategy == "" && !p.preferReplay()
	if included && (p.Replay == "" || p.Mode == "landing" && keepPrefix) {
		p.Action, p.Reason = "unchanged", "目标已包含在工作树历史中"
		p.Order = []string{p.ID}
		return nil
	}
	if tr.Synced != "" && p.Replay == "" && p.Mode != "pending" {
		if ok, err := g.ancestor(tr.Synced, p.Base); err != nil || !ok {
			return errors.New("新基线不包含此前同步版本，请先核对历史")
		}
	}
	ff, e := g.ancestor(p.Before, p.Base)
	if e != nil {
		return e
	}
	if ff {
		p.Action, p.Reason = "ff-only", "可直接快进"
		return nil
	}
	p.Reason = "按仓库或项目同步策略"
	if in.Strategy != "" {
		p.Reason = "本次明确选择的策略"
	}
	if p.Shared {
		if !p.preferReplay() {
			p.Recommended = "merge"
		}
		if in.Strategy == "" {
			p.Action = p.Recommended
			p.Reason = "协作情况未确认、多人维护或有已共享下游时优先合并"
			if p.Collaboration == "solo" && len(p.Published) == 0 {
				p.Reason = "单人维护，按项目策略同步，改写已共享历史须另行确认"
			}
		}
		if p.LocalBase != "" && p.Action == "rebase" {
			p.PublishRisk = "仅在本地改写。未查询远端，若发布需另行核实协作情况、旧提交和安全强推授权"
		} else if p.Action == "rebase" && p.Collaboration != "solo" && p.Collaboration != "team" {
			return errors.New("SHARED_BRANCH 请核实分支由单人还是多人维护，选择 collaboration=solo 或 team 后再规划 rebase，也可选择 merge")
		}
	}
	if p.Mode == "parent" && p.Main != "" {
		ok, err := g.ancestor(p.Main, p.Base)
		if err != nil {
			return err
		}
		if !ok {
			if p.Replay != "" || in.Strategy == "rebase" {
				return errors.New("父版本不包含已同步主干，请先更新父任务，避免丢失主干改动")
			}
			p.Action, p.Recommended, p.Reason = "merge", "merge", "保留此前单独同步的主干"
		}
	}
	if p.Mode == "parent" && p.Rewritten {
		if p.Action == "merge" {
			return errors.New("父历史已改写，不能直接并入替换版本，请核对实际增量，确认后从原分界 rebase")
		}
		p.Recommended = "rebase"
	}
	if p.Action == "rebase" || p.Recommended == "rebase" {
		// Only the range that would actually be replayed needs to be linear.
		start := p.Base
		if p.Replay != "" {
			start = p.Replay
		}
		merges, err := g.run("rev-list", "--merges", "-1", start+".."+p.Before)
		if err != nil {
			return err
		}
		if merges != "" && p.LocalBase != "" && in.Strategy == "rebase" {
			if p.Rewritten {
				return errors.New("合并提交跨越已改写的来源边界，无法证明重放范围，请先比对实际增量")
			}
			p.Graph = &replayGraph{}
		} else if merges != "" {
			if in.Strategy == "rebase" || p.Mode == "parent" && p.Replay != "" {
				return errors.New("重放范围含合并提交，请保留历史或先核对实际增量")
			}
			p.Action, p.Recommended, p.Reason = "merge", "merge", "已有合并提交，保留历史结构"
		}
	}
	if p.Action != "rebase" {
		return nil
	}
	if len(p.Order) > 1 {
		p.Reason = "双方均为私有分支，建议先同步父任务再重放本任务。本计划只更新当前工作树"
	}
	if p.Shared {
		if err := p.planRewrite(g, tr); err != nil {
			return err
		}
	}
	return p.prepareReplay(g)
}
