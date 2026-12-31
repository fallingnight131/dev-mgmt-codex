package dm

import (
	"errors"
	"maps"
	"slices"
)

type finishReceipt struct {
	CacheIdle bool                `json:"cache_idle,omitempty" yaml:"cache_idle,omitempty"`
	ID        string              `json:"id"`
	Ticket    string              `json:"ticket"`
	Turns     map[string]string   `json:"turns"`
	Receipts  map[string]string   `json:"receipts"`
	Detached  map[string][]string `json:"detached"`
	Confirm   bool                `json:"confirm"`
}

func archiveFinish(w *workspace, in finishReceipt) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if in.Ticket == "" && valid(in.ID) == nil {
		// v0.5 may already have removed the worktrees and archived all
		// sessions. Resume only the recorded local state transition.
		var prior archivedArgs
		t, e := w.task(in.ID)
		if e != nil || t.State != "closing" || w.read("local/archived/"+in.ID+".yaml", &prior) != nil || prior.ID != in.ID {
			return nil, errors.New("缺少归档票据，请先核实交接记录")
		}
		return archivedTask(w, archivedArgs{ID: in.ID, Receipts: in.Receipts})
	}
	if valid(in.ID) != nil || !in.Confirm || safeObject(in) != nil {
		return nil, errors.New("需要核实本次脱敏的归档回执及确认")
	}
	var rec finishRecord
	if e := w.read(finishFile(in.ID), &rec); e != nil {
		return nil, e
	}
	scope := rec.Scope
	ticket := fingerprint([]any{scope.Plan, rec.Documents, rec.Turns})
	if scope.Workspace != fingerprint(w.Root) || scope.hash() != scope.Plan || scope.ID != in.ID ||
		len(scope.Members) == 0 || rec.Next < 0 || rec.Next > len(scope.Members) ||
		(rec.Stage == "done") != (rec.Next == len(scope.Members)) || rec.Ticket != in.Ticket || ticket != in.Ticket ||
		!slices.Contains([]string{"prepared", "applying", "done"}, rec.Stage) {
		return nil, errors.New("结束计划不匹配，请先用 task close 核实记忆交接")
	}
	if rec.Stage == "done" {
		return rec, nil
	}
	if !maps.Equal(rec.Turns, in.Turns) || len(in.Receipts) != len(rec.Turns) {
		return rec, errors.New("缺少归档回执或会话有新消息，先补提记忆")
	}
	for index, m := range scope.Members {
		if e := w.verifyFinishNote(rec.Documents[m.ID]); e != nil {
			return rec, e
		}
		if index < rec.Next {
			continue
		}
		checkInputs := true
		if index == rec.Next && rec.Started {
			current, err := w.task(m.ID)
			if err != nil {
				return rec, err
			}
			// Retirement and archival themselves can change memory, pictures
			// and session bindings. Before that point all evidence must match.
			checkInputs = current.State != "closing" && current.State != "closed" && !(scope.Mode == "park" && current.State == "paused")
		}
		if checkInputs {
			if edition := rec.Documents[m.ID].Research; edition != nil {
				if err := w.checkResearchSources(edition); err != nil {
					return rec, err
				}
			}
			_, current, e := w.finishScene(m, scope.Mode)
			if e != nil {
				return rec, e
			}
			if current != rec.Documents[m.ID].Inputs {
				return rec, errors.New("交接记忆或图片清单已变化，请补提并回读")
			}
		}
		for _, sid := range m.Sessions {
			if !allPresent(in.Receipts[sid]) {
				return rec, errors.New("缺少会话归档回执")
			}
			if !checkInputs {
				if e := w.pictureClear(session{ID: sid, Task: m.ID}); e != nil {
					return rec, e
				}
			}
		}
		for _, item := range m.Repos {
			if item.Attached && !slices.Contains(in.Detached[m.ID], item.Repo) {
				return rec, errors.New("请先核实桌面端已解除工作树挂接")
			}
		}
	}
	proof := fingerprint(in)
	if rec.Stage == "prepared" {
		check, e := w.planFinish(finishTaskArgs{ID: scope.ID, Mode: scope.Mode, Preserve: scope.Preserve})
		// Revalidate Git and handovers independently. Cache drift cannot
		// invalidate an archive receipt or widen a cleanup authorization.
		check.Cache = scope.Cache
		if e != nil || check.hash() != scope.Plan || len(check.Blocked) > 0 {
			return rec, errors.New("PLAN_CHANGED 计划或现场已变化，保留所有工作树")
		}
		rec.Stage, rec.Proof = "applying", proof
		if e = w.save("local/task-finish/"+ticket+".yaml", in); e != nil {
			return nil, e
		}
		if e = w.save(finishFile(in.ID), rec); e != nil {
			return nil, e
		}
	} else if rec.Proof != proof {
		return nil, errors.New("归档回执与中断前不一致")
	}
	for rec.Next < len(scope.Members) {
		m := scope.Members[rec.Next]
		t, e := w.task(m.ID)
		if e != nil {
			return rec, e
		}
		ids, e := w.descendants(scope.ID)
		if e != nil || !slices.Equal(ids, scope.Descendants) && !(rec.Started && (t.State == "closing" || t.State == "paused" && scope.Mode == "park")) {
			return rec, errors.New("派生范围变化，暂停继续清理")
		}
		if !rec.Started {
			now, e := w.closePlanFor(t, scope.policy())
			if e != nil || now.Plan != m.Plan || len(now.Blocked) > 0 {
				return rec, errors.New("资源在回收前发生变化，请核实剩余项")
			}
			rec.Started = true
			if e = w.save(finishFile(in.ID), rec); e != nil {
				return nil, e
			}
		}
		if e = w.finishMember(t, m, rec, in); e != nil {
			return rec, e
		}
		rec.Next++
		rec.Started = false
		if rec.Next == len(scope.Members) {
			rec.Stage = "done"
			if scope.Cache != nil {
				rec.CacheState = "pending"
			}
		}
		if e = w.save(finishFile(in.ID), rec); e != nil {
			return nil, e
		}
	}
	if scope.Cache != nil {
		rec.CacheState = w.retireCaches(scope, in.CacheIdle)
		return rec, w.save(finishFile(in.ID), rec)
	}
	return rec, nil
}

func (w *workspace) finishMember(t task, m closePlan, rec finishRecord, in finishReceipt) error {
	note := rec.Documents[t.ID]
	if t.State == "closed" {
		return nil
	}
	if t.State != "closing" && (t.State != "paused" || rec.Scope.Mode != "park") && t.Rev != m.Rev {
		return errors.New("任务在回收中断后已变化")
	}
	if e := w.save(finishNote(t.ID), note); e != nil {
		return e
	}
	if rec.Scope.Mode == "park" {
		if t.State != "paused" {
			t.State = "paused"
			if e := t.save(w); e != nil {
				return e
			}
		}
		for _, r := range m.Repos {
			tr := t.Repos[r.Repo]
			if tr == nil || tr.Branch != r.Branch || tr.Worktree != r.Worktree || tr.Parked != "" && tr.Parked != r.Head ||
				tr.Attached && !r.Attached || tr.Owner != "" && !slices.Contains(m.Sessions, tr.Owner) && tr.Parked == "" {
				return errors.New("暂停任务归属或分支已变化")
			}
			if _, err := parkTree(w, parkArgs{ID: t.ID, Repo: r.Repo, Revision: t.Rev, Head: r.Head, Idle: true, Detached: true, Confirm: true}); err != nil {
				return err
			}
			var err error
			t, err = w.task(t.ID)
			if err != nil {
				return err
			}
		}
		var s sessions
		if e := w.read(sessionsFile, &s); e != nil {
			return e
		}
		s.Others = slices.DeleteFunc(s.Others, func(x session) bool { return x.Task == m.ID && slices.Contains(m.Sessions, x.ID) })
		return w.save(sessionsFile, s)
	}
	policy := rec.Scope.policy()
	current, e := w.closePlanFor(t, policy)
	if e != nil {
		return e
	}
	if len(current.Blocked) > 0 || !slices.Equal(current.Sessions, m.Sessions) && !(t.State == "closing" && len(current.Sessions) == 0 && len(current.Repos) == 0) {
		return errors.New("回收条件已变，请保留现场")
	}
	for _, item := range current.Repos {
		i := slices.IndexFunc(m.Repos, func(r retire) bool { return r.Repo == item.Repo })
		if i < 0 || item.Branch != m.Repos[i].Branch || item.Head != "" && item.Head != m.Repos[i].Head || item.Worktree != m.Repos[i].Worktree || item.Snapshot != "" && item.Snapshot != m.Repos[i].Snapshot || item.Attached != m.Repos[i].Attached {
			return errors.New("待回收的分支、版本或工作树已经改变")
		}
	}
	if len(current.Repos) > 0 || t.State != "closing" {
		if _, e = closeTask(w, closeArgs{ID: t.ID, policy: policy, Plan: current.Plan, Confirm: true, Idle: true, Detached: in.Detached[t.ID], Summary: note.Summary}); e != nil {
			return e
		}
	}
	receipts := map[string]string{}
	for _, sid := range m.Sessions {
		receipts[sid] = in.Receipts[sid]
	}
	_, e = archivedTask(w, archivedArgs{ID: t.ID, Receipts: receipts})
	return e
}
