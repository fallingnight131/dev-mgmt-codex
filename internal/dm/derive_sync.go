package dm

import "errors"

func (tr *taskRepo) syncedTo(in syncArgs, sha string) {
	tr.Synced = sha
	if o := tr.Origin; o != nil && o.Resolution == "" {
		if in.ParentVersion != "" {
			o.Tip = sha
		} else {
			o.Landed = sha
		}
	}
}

// A normal sync follows the actual delivery target once the parent landed.
// Parent updates are opt-in, even if the two tasks were created together.
func (w *workspace) syncDestination(t task, in syncArgs, r repository, original, g git) (string, bool, error) {
	tr := t.Repos[in.Repo]
	o := tr.Origin
	if o == nil || o.Resolution != "" || o.Landed != "" {
		if in.ParentVersion != "" || in.ReplayFrom != "" {
			return "", false, errors.New("没有待同步的父任务")
		}
		if o != nil {
			sha, e := w.formalBase(in.Repo, tr, original)
			return sha, false, e
		}
		sha, e := w.baseID(in.Repo, r, original, tr.Base)
		return sha, false, e
	}
	var sha string
	var e error
	if in.ParentVersion != "" {
		req := repoRequest{Version: in.ParentVersion}
		if req.Version != "pushed" && req.Version != "remote" && req.Version != "local" {
			return "", false, errors.New("仅能同步已提交的父版本")
		}
		next := &preparedRepo{taskRepo: &taskRepo{}}
		if err := w.deriveRepo(t, in.Repo, req, next, original); err != nil {
			return "", false, err
		}
		sha = next.Start
	} else {
		sha, e = w.formalBase(in.Repo, tr, original)
		if e != nil {
			return "", false, e
		}
		if ready, err := w.landed(in.Repo, tr, g, sha); err != nil || !ready {
			return "", false, errors.New("来源尚未核实合入，请先核实正式目标或指定 parent_version")
		}
	}
	included, e := g.ancestor(o.Tip, sha)
	if e != nil || included {
		return sha, false, e
	}
	// A shared branch can incorporate the verified landing by merge without
	// rewriting its already published commits. Never merge an unverified
	// replacement parent through this exception.
	sharedMerge := in.ParentVersion == "" && in.Strategy == "merge"
	if in.ReplayFrom != o.Tip || in.Strategy != "rebase" && !sharedMerge {
		return "", false, errors.New("需核实历史改写并指定实际父提交 replay_from 和同步策略")
	}
	ok, e := g.ancestor(o.Tip, "HEAD")
	if e != nil || !ok {
		return "", false, errors.New("派生分界已变化")
	}
	if sharedMerge {
		return sha, true, nil
	}
	if merges, err := g.run("rev-list", "--merges", o.Tip+"..HEAD"); err != nil || merges != "" {
		return "", false, errors.New("派生历史含合并提交或无法核实，先人工确认")
	}
	return sha, true, nil
}
