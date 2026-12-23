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

var initModes = []string{organizeMode, freshMode, inPlaceMode}

type initReview struct {
	Remainder  map[string]string
	Inspection layoutInspection
	Updates    map[string]reviewedFile
	LinkMoves  []move
	Root       *rootLayout
	Resumed    *rootLayout
	Plan       string
	Index      conventionIndex
	Catalog    catalog
	Questions  []initQuestion
	Changed    []string
	Branches   map[string]branchReview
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
	change, err := w.rootChange()
	if err != nil {
		return nil, err
	}
	if change.State == "moving" {
		return Object{"root": w.Root, "recovery": change.Layout, "recovery_plan": fingerprint(change), "next": "ROOT_RECOVERY_REQUIRED 先核实清单，由原会话确认后用 init recover 恢复原位，再重新计划。"}, nil
	}
	inventory := Object{"root": w.Root, "initialized": w.initialized(), "repositories": map[string]Object{}, "top_level": []string(nil)}
	if !a.Reorganize {
		inventory, err = initInventory(w)
		if err != nil {
			return nil, err
		}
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
	if exists(filepath.Join(w.Root, ".git")) && !w.initialized() {
		recommendation = organizeMode
	}
	if p.Index.Mode != "" {
		recommendation = p.Index.Mode
	}
	inventory["mode_question"] = Object{"subject": "请选择初始化模式", "options": initModes, "recommended": recommendation,
		"labels": Object{freshMode: "全新初始化，创建标准目录", organizeMode: "整理式初始化，将根仓库迁入 repos 并整理确认项", inPlaceMode: "原位接入，保留现有规范和目录"}}
	inventory["session_questions"] = desktopQuestions()
	roots := append([]string{"."}, keys(inventory["repositories"].(map[string]Object))...)
	var current journal
	if err = optional(w.read(journalFile, &current)); err != nil {
		return nil, err
	}
	current.Mode = p.Index.Mode
	if current.Mode == "" {
		current.Mode = organizeMode
	}
	layout, err := w.layoutReview(current)
	if err != nil {
		return nil, err
	}
	for i := range layout {
		w.classify(&layout[i], true, &roots)
	}
	inventory["layout_review"] = layout
	inventory["runtime_evidence"] = w.runtimeEvidence(roots, a.Containers)
	inventory["mode"] = p.Index.Mode
	inventory["sources"] = p.Index.Sources
	inventory["changed"] = p.Changed
	inventory["conflicts"] = p.Questions
	inventory["branches"] = p.Branches
	inventory["root_repository"] = p.Root
	if p.Resumed != nil {
		inventory["relocated_repository"] = p.Resumed
	}
	inventory["path_updates"] = p.Updates
	inventory["layout_plan"] = p.Inspection
	inventory["plan"] = p.Plan
	inventory["next"] = "首次接入先弹框选模式。结合规范补齐 catalog、rules 和 conflicts，按选定模式重跑 init plan。逐项弹框确认后将原输入、plan、answers 和 confirm 交给 init apply。"
	if exists(filepath.Join(w.Root, ".git")) && p.Root == nil && p.Index.Mode != inPlaceMode {
		inventory["next"] = "根目录是 Git 仓库。整理式请以 path 为 . 登记原仓库，核对迁入 repos/<仓库ID> 的清单，原位接入保持路径。"
	}
	if p.Resumed != nil && p.Plan == "" {
		inventory["next"] = "根仓库已迁入 " + p.Resumed.Target + "，请补齐原 catalog、职责和分支设置，继续核对。不要重复移动。"
	}
	if a.Reorganize {
		inventory["reorganize"] = true
		inventory["next"] = "仅按清单重新整理。核对拆分、引用、运行交接和逐项保留，不重做会话、仓库或身份配置。"
		delete(inventory, "session_questions")
		delete(inventory, "mode_question")
	}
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
	if j.Transfer.pending() {
		return p, errors.New("INIT_RUNTIME_PENDING 先用 init runtime 核实迁移或回退")
	}
	if pending := j.PendingLayout; pending != nil {
		p.Inspection.Pending = pending
		if !a.Reorganize || a.Runtime != nil || !slices.Equal(pending.Moves, a.Moves) || !slices.Equal(pending.Links, a.PathUpdates) {
			p.Inspection.Blocked = append(p.Inspection.Blocked, "先用 reorganize 和 pending_layout 的原迁移清单恢复中断，补齐引用和目录决定")
		}
	}
	if a.Runtime != nil && !a.Reorganize {
		return p, errors.New("运行环境迁移需在接管后单独用 reorganize 计划")
	}
	ch, err := w.rootChange()
	if err != nil {
		return p, err
	}
	if ch.State == "moving" {
		return p, errors.New("ROOT_RECOVERY_REQUIRED 请先执行 init plan 并核实恢复范围")
	}
	resuming := ch.State == "verified" && j.State == "in_progress" && j.Relocation == fingerprint(ch.Layout)
	if resuming {
		if exists(filepath.Join(w.Root, ".git")) || !exists(filepath.Join(w.Root, ch.Layout.Target, ".git")) || ch.Owner != w.rootOwner(ch.Layout) {
			return p, errors.New("请由原会话核对已迁移仓库的位置和归属")
		}
		p.Resumed = &ch.Layout
		moved := ch.Layout.moves()
		c.remap(moved)
		for i, rel := range a.Rules {
			a.Rules[i] = movedName(rel, moved)
		}
		for _, q := range a.Conflicts {
			for i, rel := range q.Sources {
				q.Sources[i] = movedName(rel, moved)
			}
		}
	}
	previous := j.Mode
	if a.Reorganize && a.Mode != "" && a.Mode != organizeMode {
		return p, errors.New("仅重新整理时省略 mode，不同时请求原位或全新初始化")
	}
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
	if a.Reorganize {
		if err = w.checkReorganization(a, j); err != nil {
			return p, err
		}
		a.Mode = organizeMode
	}
	if err = w.planLayout(a, j, &p); err != nil {
		return p, err
	}
	var bound sessions
	if a.Desktop != nil || a.Ops != "" {
		if err = optional(w.read(sessionsFile, &bound)); err != nil {
			return p, err
		}
		if a.Ops != "" && (valid(a.Ops) != nil || a.Ops == w.Actor || bound.Operations.ID != "" && bound.Operations.ID != a.Ops || bound.find(a.Ops).ID != "" && bound.Operations.ID != a.Ops) {
			return p, errors.New("请核对运维会话 ID，现有职责变动需先单独交接")
		}
	}
	if a.Desktop != nil {
		ops := a.Ops
		if ops == "" {
			ops = bound.Operations.ID
		}
		if err = a.Desktop.check(w.Actor, ops); err != nil {
			return p, err
		}
		if safeObject(a.Desktop) != nil || a.Ops != "" && a.Desktop.Operations == "skip" {
			return p, errors.New("请核对运维会话选择和旧会话范围")
		}
	}
	if len(a.Moves) > 0 {
		if a.Mode != organizeMode {
			return p, errors.New("只有整理式初始化允许迁移文件")
		}
		if err = w.reviewMoves(a.Moves, j); err != nil {
			return p, err
		}
	}
	if !a.Reorganize {
		c.Mode = a.Mode
	}
	c.Extra = append(c.Extra, a.Rules...)
	slices.Sort(c.Extra)
	c.Extra = slices.Compact(c.Extra)
	current := c.Sources
	if !a.Reorganize {
		current, err = w.guideSources(c.Extra)
		if err != nil {
			return p, err
		}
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
	if a.Reorganize {
		p.Index.Mode = organizeMode
	}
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
	baseline := fingerprint(Object{"catalog": p.Catalog, "journal": j, "index": c, "config": cfg, "bound": bound, "actor": w.Actor})
	if resuming {
		id := ch.Layout.Repo
		for _, repos := range []map[string]repository{p.Catalog.Repos, a.Catalog.Repos} {
			if r, ok := repos[id]; ok && r.Path == "." {
				r.Path = ch.Layout.Target
				repos[id] = r
			}
		}
	}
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
	if p.Resumed != nil {
		if r, ok := p.Catalog.Repos[p.Resumed.Repo]; !ok || r.Path != p.Resumed.Target {
			return p, nil
		}
	}
	if !a.Reorganize {
		if err = p.reviewQuestions(w, a, cfg); err != nil {
			return p, err
		}
	}
	if len(a.PathUpdates) > 0 {
		if a.Mode != organizeMode || p.Root != nil {
			return p, errors.New("路径更新仅用于整理式初始化。根仓库先迁移，再按已核实的清单更新引用")
		}
		p.LinkMoves = a.Moves
		if len(a.Moves) == 0 {
			p.LinkMoves, err = w.relocatedPaths(ch, j, p.Catalog)
			if err != nil {
				return p, err
			}
		}
		p.Updates, err = w.reviewUpdates(a.PathUpdates, p.LinkMoves, j)
		if err != nil {
			return p, err
		}
		if len(p.Updates) > 0 {
			p.Questions = append(p.Questions, initQuestion{ID: "paths:update", Subject: "按已核对的迁移清单修改路径引用？", Options: []string{"update", "replan"}})
		}
	}
	if len(a.RootKeep) > 0 && p.Root == nil && !resuming {
		return p, errors.New("root_keep 仅用于整理根仓库")
	}
	if err = w.inspectLayout(a, j, &p); err != nil {
		return p, err
	}
	if err = p.validateQuestions(); err != nil {
		return p, err
	}
	if exists(filepath.Join(w.Root, ".git")) && a.Mode != inPlaceMode && p.Root == nil {
		return p, nil // No executable plan until the actual root checkout is registered.
	}
	a.Plan, a.Answers, a.Confirm = "", nil, false
	if a.Runtime == nil {
		a.Containers = false // Optional discovery does not authorize a runtime change.
	}
	p.Plan = fingerprint(Object{"root": w.Root, "request": a, "baseline": baseline, "branches": p.Branches, "questions": p.Questions, "relocation": p.Root, "updates": p.Updates, "remainder": p.Remainder, "layout": p.Inspection})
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
		if r.Path == "." && p.Index.Mode == organizeMode {
			if len(a.Moves) > 0 {
				return errors.New("请先单独整理根仓库，其他资料随后按清单迁移")
			}
			p.Root, err = w.planRoot(id, p.Catalog, a.RootKeep)
			if err != nil {
				return fmt.Errorf("根仓库无法安全迁移，可核对后重试或选择原位接入: %w", err)
			}
			p.Questions = append(p.Questions, initQuestion{ID: "root:" + id, Repo: id, Subject: "保留工作区根目录，将原仓库（含 .git、本地改动和忽略项）迁入 " + p.Root.Target + " 并修复已列工作树关联，还是明确保留原位？", Options: []string{"relocate", "keep"}})
		}
		p.Branches[id] = b
		if b.Branch != r.Primary || b.Dirty {
			options := []string{"adopt", "defer"}
			if !b.Dirty && b.Branch != "(detached)" && b.Head != "(initial)" {
				options = []string{"switch_primary", "adopt", "defer"}
			}
			question := fmt.Sprintf("仓库 %s 当前为 %s，主分支为 %s。如何处理当前工作？", id, b.Branch, r.Primary)
			if b.Dirty {
				question = fmt.Sprintf("仓库 %s 在 %s 有未提交改动，登记为待接管任务还是暂缓交接？", id, b.Branch)
			}
			p.Questions = append(p.Questions, initQuestion{ID: "branch:" + id, Repo: id, Subject: question, Options: options})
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
	if p.Plan == "" {
		if p.Resumed != nil {
			return p, errors.New("INIT_ROOT_REQUIRED 请按原清单补齐已迁入 " + p.Resumed.Target + " 的仓库登记")
		}
		return p, errors.New("INIT_ROOT_REQUIRED 根仓库须以 path 为 . 登记后再选整理式或原位接入")
	}
	if a.Plan == "" || a.Plan != p.Plan {
		return p, errors.New("STALE_PLAN 初始化计划缺失或已变化，请重新执行 init plan 并核对选项")
	}
	if len(p.Inspection.Blocked) > 0 {
		return p, fmt.Errorf("INIT_LAYOUT_BLOCKED %s", strings.Join(p.Inspection.Blocked, "，"))
	}
	for _, q := range p.Questions {
		value, ok := a.Answers[q.ID]
		if !ok || !slices.Contains(q.Options, value) {
			return p, fmt.Errorf("INIT_CHOICE_REQUIRED %s 需要用户明确选择，不能默认采用推荐项", q.ID)
		}
		if strings.HasPrefix(q.ID, "layout:retain:") {
			if value != "retain" {
				return p, errors.New("请先按用户选择拆分目录、修正引用并重新计划")
			}
			continue
		}
		if q.ID == "layout:local" || q.ID == "layout:runtime" {
			if value != "move" {
				return p, errors.New("请按选择调整本机资料或运行迁移清单并重新计划")
			}
			continue
		}
		if q.ID == "layout:empty" {
			if value != "remove" {
				return p, errors.New("请先取消空目录清理后重新计划")
			}
			continue
		}
		if q.ID == "paths:update" {
			if value != "update" {
				return p, errors.New("请重新核对迁移与引用更新清单")
			}
			continue
		}
		if q.ID == "paths:keep" {
			if value != "keep" {
				return p, errors.New("请补齐引用修正清单并重新计划")
			}
			continue
		}
		if strings.HasPrefix(q.ID, "branch:") || strings.HasPrefix(q.ID, "root:") {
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
		if strings.ContainsAny(m.From+m.To, `\`) || protected(m.From) || slices.Contains([]string{".workspace", ".worktrees", "worktrees", "references", "agents.md", "agents.override.md"}, first) ||
			!moveTarget(m.To) || privateFolder(m.From) {
			return fmt.Errorf("不能迁移保留路径 %s 或使用无效目标 %s", m.From, m.To)
		}
		for _, name := range []string{m.From, m.To} {
			path := strings.ToLower(name) + "/"
			for _, old := range used {
				if strings.HasPrefix(path, old) || strings.HasPrefix(old, path) {
					return errors.New("INIT_MOVE_CONFLICT 迁移路径重叠，请另选目标重做计划或确认保留原位")
				}
			}
			used = append(used, path)
		}
		if !exists(src) && exists(dst) && j.Moves[m.From+" -> "+m.To] != "" {
			continue
		}
		if !exists(src) || exists(dst) || j.Moves[m.From+" -> "+m.To] == "verified" {
			return fmt.Errorf("INIT_MOVE_CONFLICT %s -> %s 源缺失或目标已存在，请弹框另选目标重做计划或确认保留原位", m.From, m.To)
		}
	}
	return nil
}
