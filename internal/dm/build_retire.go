package dm

import "errors"

type retireBuildArgs struct {
	Task     string `json:"task"`
	Lane     string `json:"lane"`
	Evidence string `json:"evidence"`
	Idle     bool   `json:"idle"`
	Plan     string `json:"plan"`
	Confirm  bool   `json:"confirm"`
}

// Retiring an obsolete platform, recipe or interrupted experiment only
// relinquishes its claims. Orphans still need separate positive evidence.
// No other recipe loses a reference and pinned units always stay pinned.
func retireBuild(w *workspace, a retireBuildArgs) (any, error) {
	if w.buildOwner(a.Task) != nil || valid(a.Lane, a.Evidence) != nil || safeObject(a) != nil {
		return nil, errors.New("停用记录需要原任务、构建记录 ID 和脱敏依据")
	}
	if e := w.cacheIdle(); e != nil {
		return nil, e
	}
	b, e := w.buildBook(a.Task)
	if e != nil {
		return nil, e
	}
	run, ok := b.Runs[a.Lane]
	if !ok {
		return nil, errors.New("找不到该任务的构建记录")
	}
	book, e := w.cacheBook()
	if e != nil {
		return nil, e
	}
	if e = w.expandGroups(book, a.Task); e != nil {
		return nil, e
	}
	before := fingerprint(b)
	removed := buildUsage{Runs: map[string]buildRecord{a.Lane: run}}
	delete(b.Runs, a.Lane)
	review, retained := []string{}, []string{}
	for _, id := range keys(book) {
		c := book[id]
		if c.Task != a.Task || !removed.referenced(c) || c.Kind == "location" || c.Kind == "group" {
			continue
		}
		if e = w.cacheInUse(c); e != nil {
			return nil, e
		}
		if b.referenced(c) || b.Notes[id].State == "held" {
			retained = append(retained, id)
		} else {
			review = append(review, id)
			b.Notes[id] = cacheDecision{State: "unknown", Evidence: a.Evidence, At: now()}
		}
	}
	plan := fingerprint([]any{"retire-build", w.Root, w.Actor, a.Task, a.Lane, a.Evidence, before, book, review, retained})
	out := Object{"plan": plan, "recipe": run.Recipe, "review": review, "retained": retained}
	if !a.Confirm {
		return out, nil
	}
	if !a.Idle || a.Plan != plan {
		return out, errors.New("PLAN_CHANGED 先复核引用和外部写入者，确认已停用")
	}
	return out, w.saveBuildBook(a.Task, b)
}
