package dm

import (
	"errors"
	"fmt"
	"strings"
)

// A milestone is an immutable note plus the files selected for this version.
// It can cite another task without introducing a Git or scheduling dependency.
type taskResult struct {
	Version  int            `json:"version"`
	Title    string         `json:"title"`
	At       string         `json:"at"`
	Document finishDocument `json:"document"`
}

type taskResultArgs struct {
	ID            string   `json:"id"`
	Revision      int      `json:"revision"`
	Title         string   `json:"title"`
	Summary       string   `json:"summary"`
	Applicability string   `json:"applicability"`
	References    []string `json:"references"`
	Files         []string `json:"files"`
}

func publishResult(w *workspace, in taskResultArgs) (any, error) {
	t, err := w.task(in.ID)
	if err != nil {
		return nil, err
	}
	if err = w.taskRole(t, "primary"); err != nil {
		return nil, err
	}
	if err = stale(in.Revision, t.Rev); err != nil {
		return t, err
	}
	if !openTask(t) || !allPresent(in.Title, in.Summary) || safeObject(in) != nil {
		return nil, errors.New("请选择未完结的任务，填写成果名和脱敏结论")
	}
	n := handoverNote{Progress: in.Summary, Applicability: in.Applicability, References: in.References, Files: in.Files}
	var scene rotationScene
	for _, id := range keys(t.Repos) {
		tr := t.Repos[id]
		if tr.Retired {
			continue
		}
		_, g, e := w.repo(id)
		if e != nil {
			return nil, e
		}
		head, e := g.rev("refs/heads/" + tr.Branch)
		if e != nil || !objectID(head) || tr.Parked != "" && tr.Parked != head {
			return nil, fmt.Errorf("请先核实 %s 的分支版本", id)
		}
		scene.Trees = append(scene.Trees, fmt.Sprintf("%s · %s @ %s（已提交版本，不含工作区改动） %s", id, tr.Branch, head, tr.Review))
	}
	v, err := w.freezeFiles("", nil, &n)
	if err != nil {
		return nil, err
	}
	r := rotation{Title: in.Title, Source: session{Role: "result", Task: t.ID}}
	if err = w.writeHandover(&r, n, scene); err != nil {
		return nil, err
	}
	doc := finishDocument{Path: r.Note, Hash: r.Hash, Summary: in.Summary, Research: v}
	if err = w.verifyFinishNote(doc); err != nil {
		return nil, err
	}
	if err = w.checkResearchSources(v); err != nil {
		return nil, err
	}
	result := taskResult{Version: len(t.Results) + 1, Title: in.Title, At: now(), Document: doc}
	t.Results = append(t.Results, result)
	return result, t.save(w)
}

func (item taskResult) valid(id string, version int) bool {
	doc := item.Document
	return item.Version == version && doc.Research != nil && doc.Research.valid() &&
		strings.HasPrefix(doc.Path, "handovers/tasks/"+id+"/result/") && safeText(item.Title, doc.Summary) == nil
}

func (s *researchSearch) milestones(t task) {
	for i := len(t.Results) - 1; i >= 0; i-- {
		if s.query.Version != 0 && s.query.Version != i+1 {
			continue
		}
		item := t.Results[i]
		doc := item.Document
		v := doc.Research
		if !item.valid(t.ID, i+1) {
			s.warnings = append(s.warnings, t.ID+" 的阶段成果登记异常")
			continue
		}
		h := researchHit{ID: t.ID, Title: t.Title, Topic: t.ResearchTopic, Source: "milestone", Result: item.Title, Version: item.Version, State: t.State, Updated: item.At, Path: meta + "/" + doc.Path, Summary: doc.Summary}
		body, ok := s.text(h.Path)
		if !ok || digest([]byte(body)) != doc.Hash || !strings.Contains(body, v.marker()) {
			s.warnings = append(s.warnings, t.ID+" 的阶段成果原件丢失或已修改")
			continue
		}
		s.checkFiles(&h, v)
		s.include(h, body)
	}
}

// Index labels and IDs only. The artifact catalog and figure versions stay
// authoritative. A search never traverses the working trees or binary data.
type relatedResults struct {
	artifacts, figures, labels []string
}

func (s *researchSearch) loadAssets() {
	s.related = map[string]*relatedResults{}
	a, err := s.w.assets()
	if err != nil {
		s.warnings = append(s.warnings, "成果或图册索引不可读，以下结果可能不完整")
		return
	}
	get := func(id string) *relatedResults {
		if s.related[id] == nil {
			s.related[id] = &relatedResults{}
		}
		return s.related[id]
	}
	for _, item := range a.Items {
		if item.Task != "" && item.Removed == "" && safeText(item.ID, item.Kind, item.Scene, item.Dir) == nil {
			r := get(item.Task)
			r.artifacts = append(r.artifacts, item.ID)
			r.labels = append(r.labels, item.ID, item.Kind, item.Scene, item.Dir)
		}
	}
	for _, id := range keys(a.Figures) {
		f := a.Figures[id]
		if f != nil && f.Task != "" && safeText(id, f.Title, f.Category) == nil {
			r := get(f.Task)
			r.figures = append(r.figures, id)
			r.labels = append(r.labels, id, f.Title, f.Category)
			r.labels = append(r.labels, f.Aliases...)
			r.labels = append(r.labels, f.Tags...)
		}
	}
}

func (s *researchSearch) context(t task, h *researchHit) string {
	words := []string{""}
	if r := s.related[t.ID]; r != nil {
		h.Artifacts, h.Figures = r.artifacts, r.figures
		words = append(words, r.labels...)
	}
	words = append(words, t.Issues...)
	for id, r := range t.Repos {
		words = append(words, id, r.Branch, r.Review, r.Pushed, r.Merged)
	}
	for _, old := range t.Removed {
		words = append(words, old.Repo, old.Record.Branch, old.Head, old.Record.Review)
	}
	if t.State != "closed" {
		var c checkpoint
		if err := optional(s.w.read(checkpointPath(t.ID), &c)); err != nil || safeObject(c) != nil {
			s.warnings = append(s.warnings, t.ID+" 的阶段记录无法核实")
		} else if c.Note.Progress != "" {
			words = append(words, c.Note.Progress, c.Note.Decisions, c.Note.Applicability)
			words = append(words, c.Note.References...)
			if h.Summary == "" {
				h.Summary = c.Note.Progress
			}
		}
	}
	return strings.Join(words, "\n")
}
