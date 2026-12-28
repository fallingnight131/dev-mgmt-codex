package dm

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The Agent translates intent. Git validates ref syntax separately. Existing
// branches keep their exact names when the workspace adopts them.
var englishBranch = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._/-]*$`)

type taskBaseline struct {
	Origin    *taskOrigin `json:"origin,omitempty"`
	Path      string      `json:"path"`
	Ref       string      `json:"ref"`
	Start     string      `json:"start"`
	Missing   bool        `json:"missing,omitempty"`
	FetchedAt string      `json:"fetched_at,omitempty"`
	Latest    *fetchArgs  `json:"latest,omitempty"`
}

type preparedRepo struct {
	*taskRepo
	basis taskBaseline
}

type taskPlan struct {
	Plan  string                  `json:"plan"`
	Repos map[string]repoRequest  `json:"repositories"`
	Bases map[string]taskBaseline `json:"baselines"`
}

// Identify the actual starting ref and describe a possible fetch without
// contacting a remote. A local feature branch need not have a remote peer.
func describeBase(id string, r repository, g git, base string, point basePoint) (taskBaseline, error) {
	b := taskBaseline{Path: r.Path, Ref: point.ref, Start: point.sha}
	last, remoteRef := point.last, point.remoteRef
	name, ok := strings.CutPrefix(remoteRef, "refs/remotes/")
	if !ok {
		return b, nil
	}
	remote, _, _ := strings.Cut(name, "/")
	hash, err := g.remoteHash(remote, false)
	if err != nil {
		return b, err
	}
	if last.Origin != "" && (last.Origin != hash || last.Ref != remoteRef) {
		return b, errors.New("远端基线绑定变化，请先核对")
	}
	if last.SHA != "" && last.SHA == b.Start && last.Ref == b.Ref {
		b.FetchedAt = last.At
	}
	b.Latest = &fetchArgs{Repo: id, Base: base, ExpectedRef: remoteRef, ExpectedRemote: hash}
	return b, nil
}

func planTask(w *workspace, a createTaskArgs) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	if a.ID != "" || a.NonCode || a.Confirm || len(a.Repos) == 0 || strings.TrimSpace(a.Title) == "" {
		return nil, errors.New("task plan 只需新任务标题、仓库和建议分支，确认前无需编号")
	}
	if err := safeText(a.Title, a.Requirements); err != nil {
		return nil, err
	}
	_, p, err := w.prepareTask(a, false)
	return p, err
}

// An empty ID is the read-only phase, before allocation and session binding.
// Pin user-visible scope and Git objects, excluding the eventual writer and ID.
func (w *workspace) prepareTask(a createTaskArgs, adopt bool) (task, taskPlan, error) {
	t := task{Parent: a.Parent, ID: a.ID, Title: a.Title, State: "creating", Depends: a.Depends, Issues: a.Issues, Repos: map[string]*taskRepo{}}
	p := taskPlan{Repos: map[string]repoRequest{}, Bases: map[string]taskBaseline{}}
	if a.ResearchTopic != "" {
		if !a.NonCode || len(a.Repos) != 0 || !portable(a.ResearchTopic) || safeText(a.ResearchTopic) != nil {
			return t, p, errors.New("research_topic 仅用于无代码调研任务，请使用安全的主题目录名")
		}
		t.ResearchTopic = a.ResearchTopic
	}
	if a.Parent != "" {
		if adopt || a.NonCode || a.ID == a.Parent || slices.Contains(a.Depends, a.Parent) {
			return t, p, errors.New("派生任务请单独指定 from_task，不能自引用、接管或重复列入 depends_on")
		}
		parent, err := w.task(a.Parent)
		if err != nil || !canRoute(parent) || parent.State == "pending" {
			return t, p, errors.New("来源任务不存在或尚未就绪")
		}
	}
	issues := map[string]int{}
	for _, id := range a.Issues {
		if _, duplicate := issues[id]; duplicate {
			return t, p, errors.New("请移除重复的问题 ID")
		}
		i, err := w.issue(id)
		if err != nil {
			return t, p, err
		}
		issues[id] = i.Revision
	}
	for _, dep := range a.Depends {
		if _, err := w.task(dep); err != nil {
			return t, p, err
		}
	}
	bindings := Object{}
	for id, input := range a.Repos {
		if !adopt && a.ID != "" && input.Base == "" {
			return t, p, fmt.Errorf("%s: 请提供用户确认的基线 base", id)
		}
		if input.Owner == "" {
			input.Owner = a.Owner
		}
		r, err := w.prepareRepo(t, id, input, adopt)
		if err != nil {
			return t, p, fmt.Errorf("%s: %w", id, err)
		}
		if !adopt && a.ID != "" {
			switch input.BaseChoice {
			case "recommended", "custom":
			case "latest":
				if r.basis.Latest == nil || r.basis.FetchedAt == "" || r.StartRef != r.basis.Latest.ExpectedRef {
					return t, p, fmt.Errorf("%s: 使用最新基线需要核实对应的获取回执", id)
				}
			default:
				return t, p, fmt.Errorf("%s: 请按用户选择填写 base_choice (recommended, latest, custom)", id)
			}
			r.BaseChoice, r.BaseFetchedAt = input.BaseChoice, r.basis.FetchedAt
		}
		t.Repos[id] = r.taskRepo
		p.Repos[id] = repoRequest{Branch: r.Branch, Base: r.Base, Target: r.Delivery.Target, Version: input.Version, Commit: input.Commit, Files: input.Files}
		p.Bases[id] = r.basis
		bindings[id] = Object{"delivery": r.Delivery, "remotes": r.Remotes}
	}
	if !adopt && len(t.Repos) != 0 {
		if err := w.checkBranchOwners(t); err != nil {
			return t, p, err
		}
	}
	for _, b := range p.Bases {
		if b.Missing {
			return t, p, nil // Can offer a scoped fetch, but no executable plan yet.
		}
	}
	p.Plan = fingerprint(Object{"root": w.Root, "title": a.Title, "requirements": a.Requirements, "from_task": a.Parent, "dependencies": a.Depends, "issues": issues, "proposal": p, "bindings": bindings})
	return t, p, nil
}

// A newly allocated branch can already have an owner before its first
// commit exists. The task registry also identifies dependent branch starts.
func (w *workspace) checkBranchOwners(t task) error {
	all, err := w.tasks()
	if err != nil {
		return err
	}
	for _, previous := range all {
		if previous.State == "closed" {
			continue
		}
		for id, r := range t.Repos {
			old := previous.Repos[id]
			if old == nil || old.Retired {
				continue
			}
			if old.Branch == r.Branch || r.Delivery.Source != "" && r.Delivery.PushRemote == old.Delivery.PushRemote && r.Delivery.Source == old.Delivery.Source {
				return fmt.Errorf("%s: 分支已登记在任务 %s", id, previous.ID)
			}
			if t.Parent != "" && (old.Branch == r.Delivery.Target || old.Delivery.Source != "" && old.Delivery.Source == r.Delivery.Target) {
				return fmt.Errorf("%s: 正式目标不得指向任务分支", id)
			}
			if old.Branch == r.Base && !slices.Contains(t.Depends, previous.ID) {
				return fmt.Errorf("%s: 基线属于任务 %s，请核实并登记 depends_on", id, previous.ID)
			}
		}
	}
	return nil
}
