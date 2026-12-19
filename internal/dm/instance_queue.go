package dm

import (
	"errors"
	"fmt"
	"slices"
)

// A queue entry can be made before the requested instance gets the shared
// endpoint. Scheduling never logs in, deploys, or takes over another user.
func (w *workspace) nextAcceptance(a acceptance) (Object, error) {
	out := Object{"state": "empty", "queued": len(a.Queue)}
	if a.Active != nil {
		out["state"] = "busy"
		out["batch"] = a.Active.ID
		out["instance_id"] = a.Active.Instance
		return out, nil
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	var wait []Object
	for _, q := range a.Queue {
		req := q.Request
		item := Object{"request": req.ID, "task": req.Task, "instance_id": req.Instance, "version": req.Version, "profile": req.Profile}
		r := live[req.Instance]
		switch {
		case req.Instance == "":
			item["action"] = "check_preview"
		case r.Version == "" || r.Profile != req.Profile:
			item["reason"] = "等待目标实例和运行方案"
		case r.Hold != "":
			item["reason"] = "人工占用中"
		case len(r.Run.Direct) > 0:
			item["reason"] = "需固定运行内容"
		case req.Version == "" && r.Run.Target.Source.Kind == "saved":
			item["reason"] = "请指定需要验证的历史版本"
		case req.Version != "" && req.Version != r.Version:
			item["reason"] = "等待指定版本"
		default:
			if !runsTask(r.Run, req.Task) {
				item["reason"] = "实例未包含该任务"
			} else if conflicts := live.issues(r.Run, "", true); len(conflicts) > 0 {
				item["reason"] = "资源占用中"
				item["issues"] = conflicts
			} else {
				item["action"] = "verify_and_start"
			}
		}
		if item["action"] != nil {
			if out["next"] == nil {
				out["next"] = item
				out["state"] = "candidate"
			}
		} else {
			wait = append(wait, item)
		}
	}
	if len(wait) > 0 {
		out["waiting"] = wait
		if out["next"] == nil {
			out["state"] = "waiting"
		}
	}
	return out, nil
}

func runsTask(run *instanceRun, id string) bool {
	x, _ := run.Code.Input.find(id)
	for repo := range x.Repos {
		if run.Directories[repo] != "" {
			return true
		}
	}
	return false
}

func nextInQueue(w *workspace, _ empty) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	return w.nextAcceptance(a)
}

type withdrawArgs struct {
	ID      string `json:"id"`
	Reason  string `json:"reason"`
	Confirm bool   `json:"confirm"`
}

// A change of scope never mutates a running batch or silently retargets a
// pinned version. The user can withdraw a pending request and submit a new one.
func withdrawAcceptance(w *workspace, in withdrawArgs) (any, error) {
	if !in.Confirm || valid(in.ID) != nil || in.Reason == "" || safeText(in.Reason) != nil {
		return nil, errors.New("请明确确认待撤回的请求与脱敏原因")
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	for i, q := range a.Queue {
		if q.Request.ID != in.ID {
			continue
		}
		t, e := w.task(q.Request.Task)
		if e != nil {
			return nil, e
		}
		if e = w.taskRole(t, "primary", "operations"); e != nil {
			return nil, e
		}
		rec := Object{"request": q, "reason": in.Reason, "by": w.Actor, "at": now()}
		if e = w.save("acceptance/withdrawn/"+fingerprint(q)+".yaml", rec); e != nil {
			return nil, e
		}
		a.Queue = slices.Delete(a.Queue, i, i+1)
		return rec, w.save(acceptanceFile, a)
	}
	return nil, errors.New("请求未排队，活动批次请按原流程结束")
}

func (w *workspace) batchVersion(in *startBatch) (*version, error) {
	if in.Instance == "" {
		live, e := w.instances()
		if e != nil {
			return nil, e
		}
		for _, r := range live {
			if r.Version != "" {
				return nil, errors.New("已有独立实例，请指定 instance_id，避免冻结错误的预览")
			}
		}
		p, e := w.preview()
		if e != nil {
			return nil, e
		}
		if e = w.verifyVersion(p.Current); e != nil {
			return nil, e
		}
		return p.Current, nil
	}
	if e := w.runtimeOwner(); e != nil {
		return nil, e
	}
	if e := w.checkInterrupted(); e != nil {
		return nil, e
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	r := live[in.Instance]
	if r.Version == "" || r.Hold != "" || len(r.Run.Direct) > 0 {
		return nil, errors.New("请先释放人工占用并在目标实例运行固定版本，禁止直接冻结实时工作树")
	}
	if x := live.issues(r.Run, "", true); len(x) > 0 {
		return nil, fmt.Errorf("等待 %s 释放 %s", x[0].Owner, x[0].Resource.Kind)
	}
	if in.Profile == "" {
		in.Profile = r.Profile
	}
	return &r.Run.Code, nil
}

func (w *workspace) checkBatchRuntime(b *batch) (Object, error) {
	if b.Instance == "" {
		return w.verifiedRuntime(b.Profile, &b.Version)
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	r := live[b.Instance]
	if r.Version != b.Version.ID || r.Profile != b.Profile || len(r.Run.Direct) > 0 || fingerprint(r.Run.Code) != fingerprint(b.Version) {
		return nil, errors.New("运行实例已变动")
	}
	if ok, e := w.retained(b.Version); e != nil || !ok {
		return nil, errors.New("固定版本已失效")
	}
	if e = w.verifyInstance(r.Run); e != nil {
		return nil, e
	}
	spec, e := w.boundSpec(r.Run, r.Config)
	if e != nil {
		return nil, e
	}
	for _, id := range spec.Order {
		p, err := w.probe(spec, id)
		rec := r.Services[id]
		if err != nil || p.State != "healthy" || p.Occupied || p.Resource != rec.Resource || p.Revision != rec.Revision || p.URL != rec.URL {
			return nil, fmt.Errorf("实例服务 %s 与验收版本不一致", id)
		}
	}
	return Object{"instance": b.Instance, "plan": r.Plan, "version": r.Version, "config": r.Config, "services": r.Services,
		"login_required": slices.ContainsFunc(r.Run.Claims, loginUse)}, nil
}

func (w *workspace) latestInputs(b batch, t task, x inputTask) bool {
	if b.Instance == "" {
		current, e := w.snapshotTask(t)
		return e == nil && fingerprint(current) == fingerprint(x.Repos)
	}
	live, e := w.instances()
	if e != nil {
		return false
	}
	if live[b.Instance].Run == nil {
		return false
	}
	src := live[b.Instance].Run.Target.Source
	if src.Kind == "saved" {
		return false
	} // historical requests must name their version
	// A dependency may have changed while a different task was waiting.
	// Recheck the exact selected set, not the global integration list.
	for _, member := range b.Version.Input.Tasks {
		currentTask, err := w.task(member.ID)
		if err != nil || !activeTask(currentTask) || !slices.Equal(member.Depends, currentTask.Depends) {
			return false
		}
		for _, id := range keys(member.Repos) {
			current, _, err := w.sourceSnapshot(currentTask, id, src.Content, false)
			if err != nil || fingerprint(current) != fingerprint(member.Repos[id]) {
				return false
			}
		}
	}
	for id, base := range b.Version.Input.Bases {
		repo, g, err := w.repo(id)
		if err != nil {
			return false
		}
		if base.Base == repo.Base {
			sha, err := w.baseID(id, repo, g, repo.Base)
			if err != nil || sha != base.SHA {
				return false
			}
		}
	}
	return true
}
