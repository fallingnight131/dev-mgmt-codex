package dm

import "errors"

// briefStatus describes registration only. In particular it must not call
// promptSafety, inspect a checkout or enumerate other projects' worktrees.
func briefStatus(w *workspace, _ empty) (any, error) {
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return nil, e
	}
	self := s.find(w.Actor)
	if self.ID == "" {
		return nil, errors.New("请核对当前会话绑定，未接管时用 status 查看交接进度")
	}
	book, e := w.rotations()
	if e != nil {
		return nil, e
	}
	usage, e := w.usage()
	if e != nil {
		return nil, e
	}
	state := w.Config.Rotation.advice(self, usage[self.ID], rotationCheck{}, "")
	inbox, e := w.captures()
	if e != nil {
		return nil, e
	}
	scope := w.Actor
	if self.Role == "primary" {
		scope = ""
	}
	out := Object{
		"session": self, "root": w.Root, "registered_only": true,
		"operations_route": book.opsRoute(s, w.Actor),
		"rotation":         Object{"level": state["level"], "reason": state["reason"], "stage": state["stage"], "completed_stage": usage[self.ID].Reminder.CompletedStage, "check_required": state["level"] != "none" && !book.involves(self.ID), "handover": book.involves(self.ID), "read_only": book.frozen(self.ID)},
		"figures":          Object{"inbox": len(inbox.waiting(scope))},
	}
	if self.Task != "" {
		t, e := w.task(self.Task)
		if e != nil {
			return nil, e
		}
		trees := Object{}
		for id, tr := range t.Repos {
			if tr != nil && tr.Owner == w.Actor && !tr.Retired {
				trees[id] = Object{"path": tr.Worktree, "branch": tr.Branch, "parked": tr.Parked != ""}
			}
		}
		out["task"] = Object{"id": t.ID, "state": t.State, "revision": t.Rev, "worktrees": trees}
	}
	return out, nil
}
