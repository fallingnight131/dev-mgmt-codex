package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// A finish is a two-phase protocol. No worktree can disappear at prepare
// time. Finalization needs the exact handovers and desktop receipts.
type finishTaskArgs struct {
	CacheIDs      []string                `json:"cache_ids"`
	ReplaceTicket string                  `json:"replace_ticket"`
	ID            string                  `json:"id"`
	Mode          string                  `json:"mode"`
	Plan          string                  `json:"plan"`
	Preserve      bool                    `json:"preserve_unmerged"`
	Notes         map[string]handoverNote `json:"notes"`
	Turns         map[string]string       `json:"turns"`
	Idle          bool                    `json:"idle"`
	Confirm       bool                    `json:"confirm"`
}
type finishPlan struct {
	Cache       *cacheGrant `json:"cache,omitempty" yaml:"cache,omitempty"`
	Workspace   string      `json:"workspace"`
	ID          string      `json:"id"`
	Mode        string      `json:"mode"`
	Plan        string      `json:"plan"`
	Preserve    bool        `json:"preserve_unmerged"`
	Descendants []string    `json:"descendants"`
	Members     []closePlan `json:"members"`
	Blocked     []string    `json:"blocked"`
}
type finishDocument struct {
	Unified  bool             `json:"unified,omitempty" yaml:"unified,omitempty"`
	Research *researchEdition `json:"research,omitempty" yaml:"research,omitempty"`
	Path     string           `json:"path"`
	Hash     string           `json:"sha256"`
	Summary  string           `json:"summary"`
	Inputs   string           `json:"inputs"`
}
type finishRecord struct {
	CacheState string                    `json:"cache_state,omitempty" yaml:"cache_state,omitempty"`
	Scope      finishPlan                `json:"scope"`
	Documents  map[string]finishDocument `json:"documents"`
	Turns      map[string]string         `json:"turns"`
	Ticket     string                    `json:"ticket"`
	Stage      string                    `json:"stage"`
	Next       int                       `json:"next"`
	Started    bool                      `json:"started"`
	Proof      string                    `json:"proof"`
}

func finishFile(id string) string { return "state/task-finish/" + id + ".yaml" }
func finishNote(id string) string { return "tasks/" + id + "/handover.yaml" }

func (p finishPlan) hash() string {
	p.Plan = ""
	return fingerprint(p)
}

func (p finishPlan) policy() closePolicy {
	c := closePolicy{mode: p.Mode, preserve: p.Preserve}
	for _, member := range p.Members {
		c.scope = append(c.scope, member.ID)
	}
	return c
}

// Follow explicit provenance only. A runtime dependency or a matching
// commit does not make an unrelated task eligible for recursive deletion.
func (w *workspace) descendants(root string) ([]string, error) {
	all, e := w.tasks()
	if e != nil {
		return nil, e
	}
	children := map[string][]string{}
	for _, t := range all {
		if t.Parent != "" {
			children[t.Parent] = append(children[t.Parent], t.ID)
		}
	}
	ids := []string{}
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if seen[id] {
			return errors.New("派生任务关系存在环或重复编号")
		}
		seen[id] = true
		for _, child := range children[id] {
			if e := visit(child); e != nil {
				return e
			}
		}
		if id != root {
			ids = append(ids, id)
		}
		return nil
	}
	e = visit(root)
	return ids, e
}

func (w *workspace) planFinish(a finishTaskArgs) (finishPlan, error) {
	p := finishPlan{Workspace: fingerprint(w.Root), ID: a.ID, Mode: a.Mode, Preserve: a.Preserve, Blocked: []string{}}
	if !slices.Contains([]string{"tree", "single", "park"}, a.Mode) || a.Mode == "park" && a.Preserve {
		return p, errors.New("请选择 tree、single 或 park，park 始终保留分支")
	}
	descendants, e := w.descendants(a.ID)
	if e != nil {
		return p, e
	}
	p.Descendants = descendants
	scope := []string{a.ID}
	if a.Mode == "tree" {
		scope = append(slices.Clone(descendants), a.ID)
	}
	policy := closePolicy{mode: a.Mode, preserve: a.Preserve, scope: scope}
	for _, id := range scope {
		t, err := w.task(id)
		if err != nil {
			return p, err
		}
		if t.State == "closed" {
			continue
		}
		x, err := w.closePlanFor(t, policy)
		if err != nil {
			return p, err
		}
		if t.State == "closing" {
			p.Blocked = append(p.Blocked, id+" 正在回收，先恢复原流程")
		}
		for _, why := range x.Blocked {
			p.Blocked = append(p.Blocked, id+" "+why)
		}
		p.Members = append(p.Members, x)
	}
	if len(p.Members) == 0 {
		return p, errors.New("所选范围已结束")
	}
	if len(a.CacheIDs) != 0 {
		if a.Mode == "park" {
			return p, errors.New("暂停保留缓存，需要时另用 cache clean 评估")
		}
		g, _, err := w.finishCaches(a.CacheIDs, p.policy().scope)
		if err != nil {
			return p, err
		}
		p.Cache = &g
	}
	p.Plan = p.hash()
	return p, nil
}

func protectClosure(w *workspace, p closePlan) error {
	for _, r := range p.Repos {
		if r.BackupRef == "" {
			continue
		}
		_, g, e := w.repo(r.Repo)
		if e != nil {
			return e
		}
		if old, err := g.rev(r.BackupRef); err != nil || old != r.Head {
			if err != nil || old != "" {
				return errors.New("保留引用异常，停止回收")
			}
			if _, e = g.run("update-ref", r.BackupRef, r.Head, ""); e != nil {
				return e
			}
		}
	}
	return nil
}

func finishTask(w *workspace, a finishTaskArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if valid(a.ID) != nil {
		return nil, errors.New("请提供任务编号")
	}
	var rec finishRecord
	if e := optional(w.read(finishFile(a.ID), &rec)); e != nil {
		return nil, e
	}
	if rec.Stage == "applying" && a.Mode != "" {
		if rec.Ticket == "" || a.ReplaceTicket != rec.Ticket || a.Mode != rec.Scope.Mode || a.Preserve != rec.Scope.Preserve {
			return rec, errors.New("先恢复未完成的 task archived，范围变化时用原票据 replace_ticket 复核剩余任务")
		}
		if rec.Started {
			if rec.Next < 0 || rec.Next >= len(rec.Scope.Members) {
				return rec, errors.New("原回收进度异常")
			}
			current, err := w.task(rec.Scope.Members[rec.Next].ID)
			if err != nil || current.State == "closing" || current.State == "paused" && a.Mode == "park" {
				return rec, errors.New("已有资源正在回收，先用原票据完成当前项")
			}
		}
	} else if a.ReplaceTicket != "" {
		return rec, errors.New("没有对应的中断记录")
	}
	if a.Mode == "" {
		if a.Confirm {
			return nil, errors.New("请先选择结束范围并提取记忆")
		}
		t, e := w.task(a.ID)
		if e != nil {
			return nil, e
		}
		p, e := w.closePlan(t)
		if e != nil {
			return nil, e
		}
		ids, e := w.descendants(a.ID)
		if e != nil {
			return nil, e
		}
		return Object{"choices": []string{"tree", "single", "park"}, "id": a.ID, "title": p.Title, "research_topic": p.ResearchTopic, "state": p.State, "descendants": ids, "repositories": p.Repos, "sessions": p.Sessions, "audit": w.auditSummary(a.ID), "blocked": p.Blocked, "pending": rec, "cache_candidates": w.cacheHint(append(slices.Clone(ids), a.ID)...)}, nil
	}
	p, e := w.planFinish(a)
	if e != nil || !a.Confirm {
		return p, e
	}
	if p.Plan != a.Plan || len(p.Blocked) > 0 || !a.Idle {
		return p, errors.New("PLAN_CHANGED 结束范围、资源或空闲状态未核实")
	}
	if safeObject(a) != nil || len(a.Notes) != len(p.Members) {
		return p, errors.New("每项任务都需要脱敏的交接记录")
	}
	if a.Turns == nil {
		a.Turns = map[string]string{}
	}
	if rec.Stage == "applying" {
		if e = w.save("state/task-finish/history/"+rec.Ticket+".yaml", rec); e != nil {
			return nil, e
		}
	}
	rec = finishRecord{Scope: p, Stage: "prepared", Documents: map[string]finishDocument{}, Turns: a.Turns}
	n := 0
	for _, m := range p.Members {
		for _, sid := range m.Sessions {
			n++
			if valid(a.Turns[sid]) != nil {
				return p, fmt.Errorf("请提取并核实会话 %s 的最后轮次", sid)
			}
		}
		note := a.Notes[m.ID]
		if !allPresent(note.Progress, note.Decisions, note.Open, note.Next, note.Review) {
			return p, errors.New("请先提取进度、决定、未决事项、下一步和记忆复核依据")
		}
	}
	if len(a.Turns) != n {
		return p, errors.New("会话范围不符")
	}
	for _, m := range p.Members {
		doc, err := w.finishHandover(m, a.Notes[m.ID], a.Turns, a.Mode)
		if err != nil {
			return p, err
		}
		rec.Documents[m.ID] = doc
	}
	rec.Ticket = fingerprint([]any{p.Plan, rec.Documents, rec.Turns})
	if e = w.save(finishFile(a.ID), rec); e != nil {
		return nil, e
	}
	return rec, nil
}

func (w *workspace) finishScene(m closePlan, mode string) (rotationScene, string, error) {
	scene := rotationScene{}
	var checks []string
	if mode != "park" {
		t, e := w.task(m.ID)
		if e != nil {
			return scene, "", e
		}
		for i, saved := range t.Results {
			if !saved.valid(t.ID, i+1) || w.verifyFinishNote(saved.Document) != nil {
				return scene, "", errors.New("阶段成果或原件已变化，请先核对")
			}
			checks = append(checks, fingerprint(saved))
		}
	}
	idx, e := w.memoryIndex()
	if e != nil {
		return scene, "", e
	}
	if e = idx.recheck(w); e != nil {
		return scene, "", e
	}
	scene.Memory = idx.Version
	for _, id := range keys(idx.Records) {
		item := idx.Records[id]
		if item.Fact.Scope == "task/"+m.ID && slices.Contains([]string{"active", "pending", "stale"}, item.State) {
			if e := w.memoryView(item.path(), &item, &item); e != nil {
				return scene, "", e
			}
			checks = append(checks, fingerprint(item))
			path := item.path()
			if mode != "park" {
				snapshot := item
				snapshot.State = "superseded"
				path = snapshot.path()
				if e := w.memoryView(path, nil, nil); e != nil {
					return scene, "", e
				}
			}
			scene.Facts = append(scene.Facts, fmt.Sprintf("- %s @%d (%s) · 本次处置完成后 %s/%s", id, item.Revision, item.State, meta, path))
		}
	}
	for _, r := range m.Repos {
		scene.Trees = append(scene.Trees, strings.Join([]string{r.Repo, r.Branch, r.Head, r.Worktree, r.BackupRef}, " "))
	}
	for _, sid := range m.Sessions {
		pics, err := w.pictureHandover(session{ID: sid, Task: m.ID})
		if err != nil || pics.gaps {
			return scene, "", errors.New("图片交接未完成")
		}
		checks = append(checks, pics.digest)
		scene.Figures = append(scene.Figures, pics.lines...)
	}
	return scene, fingerprint(checks), nil
}

func (w *workspace) finishHandover(m closePlan, n handoverNote, turns map[string]string, mode string) (finishDocument, error) {
	var doc finishDocument
	t, e := w.task(m.ID)
	if e != nil {
		return doc, e
	}
	scene, inputs, e := w.finishScene(m, mode)
	if e != nil {
		return doc, e
	}
	if mode != "park" {
		doc.Unified = true
		doc.Research, e = w.freezeResearch(t, m.ResearchTopic, &n)
		if e != nil {
			return doc, e
		}
		for _, saved := range t.Results {
			n.References = append(n.References, saved.Title+" → "+meta+"/"+saved.Document.Path)
		}
		for _, old := range t.Removed {
			n.References = append(n.References, fmt.Sprintf("已移除 %s · %s @ %s", old.Repo, old.Record.Branch, old.Head))
		}
	}
	for _, sid := range m.Sessions {
		n.References = append(n.References, sid+" @ "+turns[sid])
	}
	r := rotation{Title: t.Title, Source: session{Role: "finish", Task: t.ID}}
	if e = w.writeHandover(&r, n, scene); e != nil {
		return doc, e
	}
	doc.Path, doc.Hash, doc.Summary, doc.Inputs = r.Note, r.Hash, n.Progress, inputs
	return doc, w.verifyFinishNote(doc)
}
func (w *workspace) verifyFinishNote(doc finishDocument) error {
	path, e := w.db(doc.Path)
	if e != nil {
		return e
	}
	if hash, err := sumFile(path); err != nil || hash != doc.Hash {
		return errors.New("交接记忆缺失或已变化，保留现场")
	}
	if doc.Research != nil {
		return w.verifyResearch(path, doc.Research)
	}
	return nil
}

// Publish only completed handovers. A child can recover evidence even
// after the parent session and its task-scoped memory have been archived.
func taskContext(w *workspace, a byID) (any, error) {
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	if e = member(w); e != nil {
		return nil, e
	}
	notes := map[string]finishDocument{}
	for _, id := range []string{t.ID, t.Parent} {
		if id == "" {
			continue
		}
		var d finishDocument
		if e = optional(w.read(finishNote(id), &d)); e != nil {
			return nil, e
		}
		if d.Path != "" {
			if e = w.verifyFinishNote(d); e != nil {
				return nil, e
			}
			notes[id] = d
		}
	}
	return Object{"task": t, "handovers": notes}, nil
}
