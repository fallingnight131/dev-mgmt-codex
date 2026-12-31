package dm

import (
	"errors"
	"os"
	"slices"
)

type checkpointArgs struct {
	ID       string       `json:"id"`
	Revision int          `json:"revision"`
	Note     handoverNote `json:"note"`
}
type checkpoint struct {
	Revision int          `json:"revision"`
	Note     handoverNote `json:"note"`
	By       string       `json:"by"`
	At       string       `json:"at"`
}

func checkpointPath(id string) string { return "tasks/" + id + "/checkpoint.yaml" }

// This is a working note, never evidence of an idle worktree, accepted
// handover or desktop archive. Dirty files and active services may remain.
func taskCheckpoint(w *workspace, a checkpointArgs) (any, error) {
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary"); e != nil {
		return nil, e
	}
	if e = stale(a.Revision, t.Rev); e != nil {
		return nil, e
	}
	if slices.Contains([]string{"closed", "closing"}, t.State) || safeObject(a) != nil || !allPresent(a.Note.Progress, a.Note.Next) {
		return nil, errors.New("请为尚未结束的任务记录脱敏的进度与下一步")
	}
	var prev checkpoint
	file := checkpointPath(t.ID)
	if e = optional(w.read(file, &prev)); e != nil {
		return nil, e
	}
	if a.Note.References == nil {
		a.Note.References = []string{}
	}
	if prev.Revision == t.Rev && fingerprint(prev.Note) == fingerprint(a.Note) {
		return prev, nil
	}
	if prev.At != "" {
		if e = w.save("tasks/"+a.ID+"/checkpoints/"+fingerprint(prev)+".yaml", prev); e != nil {
			return nil, e
		}
	}
	result := checkpoint{t.Rev, a.Note, w.Actor, now()}
	return result, w.save(file, result)
}

// Remote disposition is explicitly a receipt. Status never fetches and a
// previously deleted remote branch may since have been recreated.
func (w *workspace) retirementStatus(t task, id string) Object {
	r := t.Repos[id]
	v := Object{"retired": r.Retired, "worktree": "unknown", "branch": r.Branch, "local": "unknown", "remote_source": r.Delivery.Source, "remote_receipt": "not_checked", "parked": r.Parked != ""}
	if p, e := w.path(r.Worktree); e == nil {
		if st, e := os.Stat(p); os.IsNotExist(e) {
			v["worktree"] = "absent"
		} else if e == nil && st.IsDir() {
			v["worktree"] = "present"
		}
	}
	if _, g, e := w.repo(id); e == nil {
		if head, e := g.rev("refs/heads/" + r.Branch); e == nil {
			if head == "" {
				v["local"] = "absent"
			} else {
				v["local"] = "present"
				v["head"] = head
			}
		}
	}
	var remote struct{ State, Branch, Head string }
	if e := w.read("tasks/"+t.ID+"/retire/"+id+"-remote.yaml", &remote); e == nil && remote.Branch == r.Delivery.Source && remote.Head == r.Pushed && objectID(r.Pushed) && slices.Contains([]string{"deleting", "removed", "absent"}, remote.State) {
		v["remote_receipt"] = remote.State
	}
	return v
}

func finishStatus(w *workspace, a byID) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	var rec finishRecord
	if e = optional(w.read(finishFile(a.ID), &rec)); e != nil {
		return nil, e
	}
	out := Object{"id": t.ID, "stage": rec.Stage, "mode": rec.Scope.Mode, "remote_live": false}
	if rec.Scope.Cache != nil {
		out["cache_state"] = rec.CacheState
		out["cache"] = rec.Scope.Cache
	}
	ids := []string{t.ID}
	if rec.Stage != "" {
		if rec.Scope.ID != t.ID || rec.Scope.hash() != rec.Scope.Plan || rec.Ticket != fingerprint([]any{rec.Scope.Plan, rec.Documents, rec.Turns}) {
			return nil, errors.New("任务回收票据异常")
		}
		ids = nil
		for _, m := range rec.Scope.Members {
			ids = append(ids, m.ID)
		}
	} else {
		out["stage"] = "not_prepared"
	}
	members := Object{}
	var bindings sessions
	if e = w.read(sessionsFile, &bindings); e != nil {
		return nil, e
	}
	for _, id := range ids {
		item, e := w.task(id)
		if e != nil {
			return nil, e
		}
		row := Object{"state": item.State, "handover": "not_recorded", "archive": "unverified"}
		if len(item.Results) > 0 {
			row["result_versions"] = len(item.Results)
		}
		var note checkpoint
		if e = optional(w.read(checkpointPath(id), &note)); e != nil {
			return nil, e
		}
		if note.At != "" {
			row["checkpoint"] = note
			row["checkpoint_current"] = note.Revision == item.Rev
		}
		doc := rec.Documents[id]
		if doc.Path == "" {
			if e = optional(w.read(finishNote(id), &doc)); e != nil {
				return nil, e
			}
		}
		if doc.Path != "" {
			if w.verifyFinishNote(doc) == nil {
				row["handover"] = "saved"
				row["path"] = doc.Path
				if doc.Research != nil {
					row["files"] = doc.Research.Files
					if doc.Research.Topic != "" {
						row["research"] = doc.Research
					}
				}
			} else {
				row["handover"] = "changed_or_missing"
			}
		}
		if rec.Proof != "" && slices.Contains([]string{"applying", "done"}, rec.Stage) {
			row["archive"] = "receipt_recorded"
		}
		if item.State == "closed" {
			var remaining []string
			for _, x := range bindings.Others {
				if x.Role == "research" && x.Task == id {
					remaining = append(remaining, x.ID)
				}
			}
			if len(remaining) > 0 {
				row["archive"] = "research_pending"
				row["pending_research_sessions"] = remaining
			}
		}
		repos := Object{}
		for repo := range item.Repos {
			repos[repo] = w.retirementStatus(item, repo)
		}
		row["repositories"] = repos
		members[id] = row
	}
	out["members"] = members
	return out, nil
}
