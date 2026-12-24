package dm

import (
	"errors"
	"strings"
)

var errSyncPending = errors.New("SYNC_PENDING 同步中断，请先用 git sync-resume 核对结果")

// The new parent boundary is not in the task record until the native Git
// operation and the user's index have both been verified. Keep the old
// boundary and the exact replay range available across process exits.
type syncCheckpoint struct {
	Sync   syncPlan `json:"sync"`
	Ref    string   `json:"recovery_ref" yaml:"recovery_ref"`
	Digest string   `json:"digest"`
}

func (cp syncCheckpoint) seal(tr *taskRepo) string {
	fields := []any{cp.Sync, cp.Ref, tr.Origin, tr.Start, tr.Synced, tr.Worktree}
	// The original tuple must still verify checkpoints created before v0.11.
	if cp.Sync.Rewrite != nil || tr.Rewrite != nil {
		fields = append(fields, tr.Rewrite, tr.Delivery, tr.Remotes, tr.Pushed, tr.Review, tr.Merged)
	}
	return fingerprint(fields)
}

type syncResumeArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Evidence string `json:"evidence"`
	Plan     string `json:"plan"`
	Confirm  bool   `json:"confirm"`
}

// Resume only the bookkeeping. Never repeat a rebase, apply a stash again,
// or guess the result if Git still reports a conflict.
func gitSyncResume(w *workspace, in syncResumeArgs) (any, error) {
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[in.Repo]
	if tr == nil || tr.PendingSync == nil {
		return nil, errors.New("没有待核实的同步记录")
	}
	cp := tr.PendingSync
	p := cp.Sync
	if p.ID != t.ID || p.Repo != in.Repo || p.Branch != tr.Branch || cp.seal(tr) != cp.Digest ||
		!strings.HasPrefix(cp.Ref, "refs/dev-mgmt/before-sync/"+t.ID+"/") {
		return nil, errors.New("同步记录或任务归属变化，请先核实")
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
	var r recovery
	if e = optional(w.read(recoveryName(in.ID, in.Repo), &r)); e != nil {
		return nil, e
	}
	if r.Phase != "" && r.Phase != "verified" {
		return nil, errors.New("先核对 task recovery 并恢复本地改动")
	}
	if saved, err := g.rev(cp.Ref); err != nil || saved != p.Before {
		return nil, errors.New("同步前恢复引用已变化")
	}
	current, e := g.rev("HEAD")
	if e != nil {
		return nil, e
	}
	action, applied := "aborted", ""
	if current != p.Before {
		if ok, err := g.ancestor(p.Base, current); err != nil || !ok {
			return nil, errors.New("无法核实已完成的同步版本")
		}
		if p.Action == "merge" {
			parents, err := g.run("show", "-s", "--format=%P", current)
			if err != nil || parents != p.Before+" "+p.Base {
				return nil, errors.New("合并结果已变化")
			}
		}
		if p.Action == "ff-only" && current != p.Base {
			return nil, errors.New("快进结果已变化")
		}
		applied, e = p.appliedAfter(g, current)
		if e != nil {
			return nil, e
		}
		action = "record"
	}
	out := Object{"id": p.ID, "repo": p.Repo, "action": action, "before": p.Before, "after": current, "base_id": p.Base, "sync": p, "recovery_ref": cp.Ref, "applied_tip": applied, "revision": t.Rev}
	plan := fingerprint(out)
	out["plan"] = plan
	if !in.Confirm {
		return out, nil
	}
	if w.Actor != tr.Owner || w.require("development") != nil || in.Plan != plan || !reviewDetail(in.Evidence) || safeText(in.Evidence) != nil {
		return out, errors.New("请由写入者复核同步计划、实际提交和暂存边界，提供依据后确认")
	}
	if e = w.runIdle(w.Actor); e != nil {
		return out, e
	}
	out["evidence"] = in.Evidence
	if action == "record" {
		tr.syncedTo(p, applied)
		tr.recordRewrite(p, cp.Ref, current)
	}
	tr.PendingSync = nil
	if e = w.save("tasks/"+t.ID+"/sync/"+in.Repo+"/"+plan+".yaml", out); e != nil {
		return out, e
	}
	return out, t.save(w)
}
