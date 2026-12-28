package dm

import (
	"errors"
	"strings"
)

func (o *taskOrigin) validVersions() bool {
	return objectID(o.Tip) && (o.Landed == "" || objectID(o.Landed)) &&
		(o.Main == "" || objectID(o.Main) && o.Landed == "") &&
		(o.Applied == "" || objectID(o.Applied) && (o.Main != "" || o.Landed != ""))
}

func (o *taskOrigin) boundary() string {
	if o.Applied != "" {
		return o.Applied
	}
	return o.Tip
}

// Main and the source boundary are independent until the source actually
// lands. In particular, merging main into a task never satisfies its MR.
func (tr *taskRepo) syncedTo(p syncPlan, applied string) {
	o := tr.Origin
	tr.Synced = p.Base
	switch p.Mode {
	case "pending", "combined":
		o.Main = p.Base
		if applied != "" {
			o.Applied = applied
		}
		if p.Mode == "pending" {
			tr.Synced = o.boundary()
		}
	case "parent":
		o.Tip = p.Base
		o.Applied = ""
	case "landing":
		o.Landed, o.Main = p.Base, ""
		// A merge preserves the physical parent prefix in the child's history.
		if p.Action == "rebase" || p.Action == "ff-only" {
			o.Applied = ""
		}
	}
}

func (w *workspace) syncDestination(t task, in syncArgs, r repository, original, g git, p *syncPlan) error {
	tr := t.Repos[in.Repo]
	o := tr.Origin
	p.Mode = "baseline"
	var e error
	if o == nil || o.Resolution == "independent" || o.Landed != "" {
		if in.ParentVersion != "" || in.ReplayFrom != "" {
			return errors.New("没有待同步的父任务")
		}
		if in.LocalBase != "" {
			p.Base, e = g.localSyncBase(tr, r, in.LocalBase)
		} else if o != nil {
			p.Base, e = w.targetBase(in.Repo, tr, r, original)
		} else {
			p.Base, e = w.baseID(in.Repo, r, original, tr.Base)
		}
		return e
	}
	p.Source, p.ParentTip, p.Applied, p.Main = o.Task, o.Tip, o.boundary(), o.Main
	if in.ParentVersion != "" {
		if o.Resolution == "inherit" {
			return errors.New("一并交付范围已确认，不能自动跟入新的父版本")
		}
		if in.ParentVersion != "pushed" && in.ParentVersion != "remote" && in.ParentVersion != "local" {
			return errors.New("仅能同步已提交的父版本")
		}
		next := &preparedRepo{taskRepo: &taskRepo{}}
		if e = w.deriveRepo(t, in.Repo, repoRequest{Version: in.ParentVersion}, next, original); e != nil {
			return e
		}
		p.Mode, p.Base = "parent", next.Start
		if p.Base != o.Tip {
			if older, err := g.ancestor(p.Base, o.Tip); err != nil || older {
				return errors.New("父任务版本比已带入的提交更早，请先核实")
			}
		}
		if p.Base == o.Tip && o.Applied != "" {
			return errors.New("已经带入该父版本，不需要重复同步")
		}
	} else {
		if in.LocalBase != "" {
			p.Base, e = g.localSyncBase(tr, r, in.LocalBase)
		} else {
			p.Base, e = w.targetBase(in.Repo, tr, r, original)
		}
		if e != nil {
			return e
		}
		if o.Main != "" {
			if ok, err := g.ancestor(o.Main, p.Base); err != nil || !ok {
				return errors.New("正式目标不包含上次已同步的主干，请核对历史")
			}
		}
		landed, err := w.sourceLanded(in.Repo, tr, g, p.Base)
		if err != nil {
			return err
		}
		if !landed {
			p.Mode = "pending"
			if o.Resolution == "inherit" {
				p.Mode = "combined"
			}
			if in.ReplayFrom != "" {
				return errors.New("来源尚未合入，不能跳过父提交")
			}
			if ok, err := g.ancestor(o.boundary(), p.Before); err != nil || !ok {
				return errors.New("派生分界已变化，请先核实同步记录")
			}
			return nil
		}
		p.Mode = "landing"
	}

	if ok, err := g.ancestor(o.boundary(), p.Before); err != nil || !ok {
		return errors.New("派生分界已变化")
	}
	included, err := g.ancestor(o.boundary(), p.Base)
	if err != nil {
		return err
	}
	if !included {
		p.Rewritten = true
		p.Replay = o.boundary()
	}
	return nil
}

// Count the inherited prefix, never infer the split
// from messages, path names or the parent's current (possibly newer) tip.
func (g git) linearRange(from, head, boundary string) (int, int, error) {
	raw, e := g.run("rev-list", "--reverse", "--parents", from+".."+head)
	if e != nil {
		return 0, 0, e
	}
	prev, count, inherited := from, 0, 0
	for line := range strings.Lines(raw) {
		row := strings.Fields(line)
		if len(row) != 2 || row[1] != prev {
			return 0, 0, errors.New("派生历史含合并提交或分界不连续，请选 merge 或人工核对")
		}
		count++
		prev = row[0]
		if prev == boundary {
			inherited = count
		}
	}
	if prev != head || boundary != "" && inherited == 0 {
		return 0, 0, errors.New("无法定位实际带入的父提交")
	}
	return count, inherited, nil
}

func (p *syncPlan) prepareReplay(g git) error {
	var parent string
	if p.Mode == "baseline" && (p.Rewrite != nil || p.LocalBase != "") {
		fork, err := g.run("merge-base", "--all", p.Before, p.Base)
		if err != nil || !objectID(fork) {
			return errors.New("无法确定唯一的主干分叉点")
		}
		p.Replay = fork
	} else if p.Mode == "pending" || p.Mode == "combined" {
		fork, err := g.run("merge-base", "--all", p.Applied, p.Base)
		if err != nil || !objectID(fork) {
			return errors.New("无法确定唯一的主干分叉点")
		}
		p.Replay, parent = fork, p.Applied
	} else if p.Mode == "landing" || p.Mode == "parent" {
		p.Replay = p.Applied
	}
	if p.Replay == "" {
		return nil
	}
	var err error
	if p.Graph != nil {
		return p.analyzeMerges(g, parent)
	}
	p.Count, p.Inherited, err = g.linearRange(p.Replay, p.Before, parent)
	return err
}

func (p syncPlan) appliedAfter(g git, head string) (string, error) {
	if p.Action != "rebase" || p.Replay == "" {
		return "", nil
	}
	if p.Graph != nil {
		return p.verifyMerges(g, head)
	}
	count, _, err := g.linearRange(p.Base, head, "")
	if err != nil || count != p.Count {
		return "", errors.New("变基提交范围异常，请先核对同步记录")
	}
	if p.Inherited == 0 {
		return "", nil
	}
	list, err := g.run("rev-list", "--reverse", p.Base+".."+head)
	commits := strings.Fields(list)
	if err != nil || len(commits) != count || p.Inherited > count || p.Inherited < 0 {
		return "", errors.New("未能验证变基后的父提交")
	}
	return commits[p.Inherited-1], nil
}
