package dm

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	freshMode    = "fresh"
	organizeMode = "organize"
	inPlaceMode  = "in_place"
)

var initModes = []string{freshMode, organizeMode, inPlaceMode}

type initReview struct {
	Plan      string
	Index     conventionIndex
	Catalog   catalog
	Questions []initQuestion
	Changed   []string
	Branches  map[string]branchReview
}

type branchReview struct {
	Branch string `json:"branch"`
	Head   string `json:"head"`
	Dirty  bool   `json:"dirty"`
}

// Include the exact source branch and HEAD in the approval. A clean checkout
// can still be an unfinished task. Ignore only the plugin's own lock directory.
func reviewBranch(g git) (branchReview, error) {
	var state branchReview
	raw, err := g.run("status", "--porcelain=v2", "--branch", "--untracked-files=normal", "--ignore-submodules=none", "--", ".", ":(exclude).dev-mgmt")
	if err != nil {
		return state, err
	}
	for line := range strings.SplitSeq(raw, "\n") {
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			state.Branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.oid "):
			state.Head = strings.TrimPrefix(line, "# branch.oid ")
		case !strings.HasPrefix(line, "# "):
			state.Dirty = true
		}
	}
	if state.Branch == "" || state.Head == "" {
		return state, errors.New("无法确认当前分支和提交")
	}
	return state, nil
}

func planInit(w *workspace, a initArgs) (any, error) {
	if a.Confirm || a.Plan != "" || len(a.Answers) != 0 {
		return nil, errors.New("init plan 只读，选择和确认留给 init apply")
	}
	inventory, err := initInventory(w)
	if err != nil {
		return nil, err
	}
	p, err := w.reviewInit(a)
	if err != nil {
		return nil, err
	}
	recommendation := freshMode
	if len(inventory["top_level"].([]string)) > 0 || len(inventory["repositories"].(map[string]Object)) > 0 {
		recommendation = organizeMode
	}
	if w.initialized() || exists(filepath.Join(w.Root, ".workspace")) || len(p.Index.Sources) > 0 {
		recommendation = inPlaceMode
	}
	if p.Index.Mode != "" {
		recommendation = p.Index.Mode
	}
	inventory["mode_question"] = Object{"subject": "请选择初始化模式", "options": initModes, "recommended": recommendation,
		"labels": Object{freshMode: "全新初始化，创建标准目录", organizeMode: "整理式初始化，只迁移确认项", inPlaceMode: "原位接入，保留现有规范和目录"}}
	inventory["mode"] = p.Index.Mode
	inventory["sources"] = p.Index.Sources
	inventory["changed"] = p.Changed
	inventory["conflicts"] = p.Questions
	inventory["branches"] = p.Branches
	inventory["plan"] = p.Plan
	inventory["next"] = "首次接入先弹框选模式。结合规范补齐 catalog、rules 和 conflicts，按选定模式重跑 init plan。逐项弹框确认后将原输入、plan、answers 和 confirm 交给 init apply。"
	return inventory, nil
}

func (w *workspace) reviewInit(a initArgs) (initReview, error) {
	p := initReview{Branches: map[string]branchReview{}, Questions: []initQuestion{}}
	c, err := w.conventions()
	if err != nil {
		return p, err
	}
	var j journal
	if err = optional(w.read(journalFile, &j)); err != nil {
		return p, err
	}
	previous := j.Mode
	if previous == "" {
		previous = c.Mode
	}
	if a.Mode == "" {
		a.Mode = previous
	}
	if a.Mode != "" && !slices.Contains(initModes, a.Mode) {
		return p, errors.New("无效初始化模式，请选择 fresh、organize 或 in_place")
	}
	if previous != "" && previous != a.Mode && j.State == "in_progress" {
		return p, errors.New("已有初始化模式不能在重试时变更")
	}
	if len(a.Moves) > 0 {
		if a.Mode != organizeMode {
			return p, errors.New("只有整理式初始化允许迁移文件")
		}
		if err = w.reviewMoves(a.Moves, j); err != nil {
			return p, err
		}
	}
	c.Mode = a.Mode
	c.Extra = append(c.Extra, a.Rules...)
	slices.Sort(c.Extra)
	c.Extra = slices.Compact(c.Extra)
	current, err := w.guideSources(c.Extra)
	if err != nil {
		return p, err
	}
	for _, rel := range a.Rules {
		if current[rel] == "" {
			return p, fmt.Errorf("未找到所选规范 %s", rel)
		}
	}
	if c.Sources != nil {
		p.Changed = changedSources(c.Sources, current)
	}
	c.Sources = current
	p.Index = c
	if a.Mode == "" {
		return p, nil
	}

	p.Catalog, err = w.catalog()
	if err = optional(err); err != nil {
		return p, err
	}
	// Bind to existing settings and journal progress as well as the new
	// proposal. Replanning after an interrupted move uses the surviving path.
	var cfg config
	if w.initialized() {
		if err = w.readConfig(); err != nil {
			return p, err
		}
		cfg = w.Config
	} else if err = yaml.Unmarshal(defaults, &cfg); err != nil {
		return p, err
	}
	baseline := fingerprint(Object{"catalog": p.Catalog, "journal": j, "index": c, "config": cfg})
	for id, r := range a.Catalog.Repos {
		if old, ok := p.Catalog.Repos[id]; ok {
			if old.Path != r.Path || r.Primary != "" && old.Primary != r.Primary {
				return p, errors.New("已登记路径或主分支变化，需要单独迁移")
			}
			continue
		}
		p.Catalog.Repos[id] = r
	}
	for id, r := range a.Catalog.References {
		if err = valid(id); err != nil {
			return p, err
		}
		if r.Access != "" && r.Access != "read-only" {
			return p, errors.New("外部参考只读")
		}
		r.Access = "read-only"
		p.Catalog.References[id] = r
	}
	if err = p.reviewQuestions(w, a, cfg); err != nil {
		return p, err
	}
	a.Plan, a.Answers, a.Confirm = "", nil, false
	p.Plan = fingerprint(Object{"root": w.Root, "request": a, "baseline": baseline, "branches": p.Branches, "questions": p.Questions})
	return p, nil
}

// Project rules can be prose. The agent supplies semantic conflicts with
// evidence; the CLI contributes checkout and structured configuration conflicts.
func (p *initReview) reviewQuestions(w *workspace, a initArgs, cfg config) error {
	for _, q := range a.Conflicts {
		if valid(q.ID) != nil {
			return errors.New("请使用独立的冲突 ID，不可冒用内置问题")
		}
	}
	p.Questions = append(p.Questions, a.Conflicts...)
	for _, id := range slices.Sorted(maps.Keys(p.Index.Decisions)) {
		d := p.Index.Decisions[id]
		if affected(d.Question, p.Changed) && !slices.ContainsFunc(a.Conflicts, func(q initQuestion) bool { return q.ID == id }) {
			p.Questions = append(p.Questions, d.Question)
		}
	}
	known := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(p.Catalog.Repos)) {
		r := p.Catalog.Repos[id]
		if err := valid(id); err != nil {
			return err
		}
		if _, ok := p.Catalog.References[id]; ok || known[strings.ToLower(r.Path)] {
			return errors.New("重复仓库路径或参考 ID")
		}
		known[strings.ToLower(r.Path)] = true
		if r.Primary == "" {
			r.Primary = "main"
		}
		if r.Base == "" {
			r.Base = r.Primary
		}
		p.Catalog.Repos[id] = r
		if suggested, ok := a.Catalog.Repos[id]; ok {
			p.addOverrideQuestions(id, suggested, cfg)
		}
		before := r
		for _, m := range a.Moves {
			if r.Path == m.To && !exists(filepath.Join(w.Root, m.To)) {
				before.Path = m.From
			}
		}
		g, err := w.original(before, false)
		if err != nil {
			return err
		}
		b, err := reviewBranch(g)
		if err != nil {
			return err
		}
		p.Branches[id] = b
		if b.Branch != r.Primary {
			options := []string{"adopt", "defer"}
			if !b.Dirty && b.Branch != "(detached)" && b.Head != "(initial)" {
				options = append(options, "switch_primary")
			}
			p.Questions = append(p.Questions, initQuestion{ID: "branch:" + id, Repo: id, Subject: fmt.Sprintf("仓库 %s 当前为 %s，主分支为 %s。如何处理当前工作？", id, b.Branch, r.Primary), Options: options})
		}
	}
	return p.validateQuestions()
}

func (w *workspace) confirmInit(a initArgs) (initReview, error) {
	if err := approval(a.Confirm); err != nil {
		return initReview{}, err
	}
	if err := valid(w.Actor); err != nil {
		return initReview{}, errors.New("初始化需要当前 --session 作为主工作会话")
	}
	p, err := w.reviewInit(a)
	if err != nil {
		return p, err
	}
	if p.Index.Mode == "" {
		return p, errors.New("INIT_MODE_REQUIRED 先弹框选择初始化模式")
	}
	if a.Plan == "" || a.Plan != p.Plan {
		return p, errors.New("STALE_PLAN 初始化计划缺失或已变化，请重新执行 init plan 并核对选项")
	}
	for _, q := range p.Questions {
		value, ok := a.Answers[q.ID]
		if !ok || !slices.Contains(q.Options, value) {
			return p, fmt.Errorf("INIT_CHOICE_REQUIRED %s 需要用户明确选择，不能默认采用推荐项", q.ID)
		}
		if strings.HasPrefix(q.ID, "branch:") {
			continue
		}
		if err = p.resolve(w, q, value); err != nil {
			return p, err
		}
		// A revised question for the same repository setting supersedes its
		// previous decision, even if the agent used a new question ID.
		if q.Setting != "" {
			for key, old := range p.Index.Decisions {
				if old.Question.Repo == q.Repo && old.Question.Setting == q.Setting {
					delete(p.Index.Decisions, key)
				}
			}
		}
		p.Index.Decisions[q.ID] = initDecision{q, value}
	}
	if len(a.Answers) != len(p.Questions) {
		return p, errors.New("存在不属于本次计划的选择")
	}
	return p, nil
}

// Check the whole list before moving the first item. When names collide the
// agent offers to keep the original or select a new path and replans.
func (w *workspace) reviewMoves(moves []move, j journal) error {
	var used []string
	for _, m := range moves {
		src, err := w.path(m.From)
		if err != nil {
			return err
		}
		dst, err := w.path(m.To)
		if err != nil {
			return err
		}
		first := strings.ToLower(strings.Split(m.From, "/")[0])
		dest := strings.Split(m.To, "/")
		if strings.ContainsAny(m.From+m.To, `\`) || protected(m.From) || slices.Contains([]string{".workspace", "worktrees", "references", "agents.md", "agents.override.md"}, first) ||
			len(dest) < 2 || !slices.Contains([]string{"repos", "references", "docs", "artifacts"}, dest[0]) || protected(m.To) {
			return fmt.Errorf("不能迁移保留路径 %s 或使用无效目标 %s", m.From, m.To)
		}
		for _, name := range []string{m.From, m.To} {
			path := strings.ToLower(name) + "/"
			for _, old := range used {
				if strings.HasPrefix(path, old) || strings.HasPrefix(old, path) {
					return errors.New("INIT_MOVE_CONFLICT 迁移路径重叠，请选择保留原位或另选目标后重做计划")
				}
			}
			used = append(used, path)
		}
		if !exists(src) && exists(dst) && j.Moves[m.From+" -> "+m.To] != "" {
			continue
		}
		if !exists(src) || exists(dst) || j.Moves[m.From+" -> "+m.To] == "verified" {
			return fmt.Errorf("INIT_MOVE_CONFLICT %s -> %s 源缺失或目标已存在，请弹框选择保留原位或另选目标后重做计划", m.From, m.To)
		}
	}
	return nil
}
