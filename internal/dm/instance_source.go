package dm

import (
	"errors"
	"fmt"
	"slices"
)

// Expand only the selected services and their dependencies. A partial run must
// never trigger an unrelated worker, migration or build.
func limitServices(s *opsSpec, names []string) (map[string]bool, error) {
	wanted := map[string]bool{}
	for _, n := range names {
		if _, ok := s.Services[n]; !ok || wanted[n] {
			return nil, fmt.Errorf("服务不存在或重复 %s", n)
		}
		wanted[n] = true
	}
	for i := len(s.Order) - 1; i >= 0; i-- {
		n := s.Order[i]
		v := s.Services[n]
		if len(names) > 0 && !wanted[n] {
			continue
		}
		wanted[n] = true
		for _, dep := range append(slices.Clone(v.Deps), v.BuildDeps...) {
			wanted[dep] = true
		}
	}
	s.Order = slices.DeleteFunc(s.Order, func(n string) bool { return !wanted[n] })
	repos := map[string]bool{}
	for _, n := range s.Order {
		if s.Placements[n].Source == "existing" && s.Placements[n].Resources == nil {
			return nil, errors.New("多实例复用前请核实外部依赖及其 resources")
		}
		if s.Placements[n].Source == "preview" {
			return nil, errors.New("旧预览入口需先适配实例参数并重新核实脚本")
		}
		for _, id := range s.Services[n].Build {
			repos[id] = true
		}
	}
	return repos, nil
}

func (w *workspace) expandInputs(src runSource, need map[string]bool) (map[string][]task, []string, error) {
	selected := map[string][]task{}
	tasks := map[string]task{}
	var order []string
	if src.Kind == "baseline" && len(src.Items) == 0 && src.Content == "" && src.Version == "" {
		for id := range need {
			selected[id] = nil
		}
		return selected, nil, nil
	}
	if src.Kind != "worktrees" || src.Version != "" || len(src.Items) == 0 || !slices.Contains([]string{"working", "head"}, src.Content) {
		return nil, nil, errors.New("请选择有效工作树、基线或保留版本")
	}
	for _, item := range src.Items {
		if item.Baseline {
			if _, ok := selected[item.Repo]; ok || !need[item.Repo] || item.Task != "" {
				return nil, nil, errors.New("基线仓库缺失或重复")
			}
			selected[item.Repo] = nil
			continue
		}
		t, e := w.task(item.Task)
		if e != nil || !activeTask(t) {
			return nil, nil, fmt.Errorf("任务 %s 不可用，请核对范围", item.Task)
		}
		found := false
		for _, id := range keys(t.Repos) {
			if !need[id] || item.Repo != "" && id != item.Repo {
				continue
			}
			list, ok := selected[id]
			if ok && (len(list) == 0 || slices.ContainsFunc(list, func(x task) bool { return x.ID == t.ID })) {
				return nil, nil, fmt.Errorf("来源重复 %s/%s", t.ID, id)
			}
			if r := t.Repos[id]; r.Parked != "" || r.Retired {
				return nil, nil, fmt.Errorf("工作树未就绪 %s/%s", t.ID, id)
			}
			selected[id] = append(list, t)
			found = true
		}
		if !found {
			return nil, nil, fmt.Errorf("本次服务不含来源 %s/%s，请核对组合", item.Task, item.Repo)
		}
		if _, ok := tasks[t.ID]; !ok {
			order = append(order, t.ID)
			tasks[t.ID] = t
		}
	}
	for _, id := range keys(need) {
		if _, ok := selected[id]; !ok {
			return nil, nil, fmt.Errorf("仓库 %s 需要指定工作树或明确选择基线", id)
		}
	}
	// Stable dependency order, including when "all" was requested.
	var sorted []string
	for len(sorted) < len(order) {
		n := len(sorted)
		for _, id := range order {
			if slices.Contains(sorted, id) {
				continue
			}
			ready := true
			for _, dep := range tasks[id].Depends {
				if _, ok := tasks[dep]; !ok {
					prior, e := w.task(dep)
					if e != nil || prior.State != "closed" {
						return nil, nil, fmt.Errorf("任务 %s 需要先选择依赖 %s", id, dep)
					}
				} else if !slices.Contains(sorted, dep) {
					ready = false
				}
			}
			if ready {
				sorted = append(sorted, id)
			}
		}
		if n == len(sorted) {
			return nil, nil, errors.New("任务依赖存在环")
		}
	}
	return selected, sorted, nil
}

func (w *workspace) sourceSnapshot(t task, id, content string, direct bool) (snapshot, string, error) {
	var list changeList
	if e := optional(w.read("tasks/"+t.ID+"/changes.yaml", &list)); e != nil {
		return snapshot{}, "", e
	}
	exclude := list.Repos[id].Exclude
	if !direct {
		local := *w
		local.Config.Preview.Uncommitted = content == "working"
		snap, e := local.snapshot(t, id, exclude)
		return snap, "", e
	}
	g, e := w.checkout(t, id, false)
	if e != nil {
		return snapshot{}, "", e
	}
	if e = g.idle(); e != nil {
		return snapshot{}, "", e
	}
	h, e := g.rev("HEAD")
	if e != nil || h == "" {
		return snapshot{}, "", errors.New("直接运行需要有效的工作树 HEAD，空仓库请先使用固定输入")
	}
	files, _, e := g.sources(h, exclude)
	return snapshot{Head: h, Commit: h}, fingerprint([]any{h, files}), e
}

func (w *workspace) savedSource(src runSource, need map[string]bool) (version, error) {
	var v version
	if valid(src.Version) != nil || len(src.Items) > 0 || src.Content != "" || w.read("state/previews/"+src.Version+".yaml", &v) != nil || v.ID != src.Version || v.Input.Branch == "instance-live" {
		return v, errors.New("保留版本不存在或包含可变工作树")
	}
	if ok, e := w.retained(v); e != nil || !ok {
		return v, errors.New("指定版本已不可用")
	}
	for id := range need {
		if !objectID(v.Heads[id]) {
			return v, fmt.Errorf("历史版本缺少仓库 %s", id)
		}
	}
	return v, nil
}

func (w *workspace) instanceCode(run *instanceRun, need map[string]bool) error {
	src := run.Target.Source
	if src.Kind == "saved" {
		v, e := w.savedSource(src, need)
		if e != nil {
			return e
		}
		run.Code = v
	} else {
		sel, order, e := w.expandInputs(src, need)
		if e != nil {
			return e
		}
		c := composition{Branch: "instance-fixed", Bases: map[string]target{}, Tasks: []inputTask{}}
		byID := map[string]map[string]snapshot{}
		deps := map[string][]string{}
		for _, id := range keys(sel) {
			items := sel[id]
			r, g, e := w.repo(id)
			if e != nil {
				return e
			}
			direct := len(items) == 1 && src.Content == "working" && !run.Target.Fixed
			if len(items) != 1 {
				base, e := w.baseID(id, r, g, r.Base)
				if e != nil || base == "" {
					return fmt.Errorf("请核对仓库 %s 的集成基线", id)
				}
				c.Bases[id] = target{r.Base, base}
			}
			for _, t := range items {
				tr := t.Repos[id]
				if len(items) > 1 && tr.Base != r.Base {
					if b, e := w.prerequisite(t, id, tr.Base); e != nil || b != r.Base {
						return fmt.Errorf("任务 %s 的 %s 基线不兼容", t.ID, id)
					}
				}
				snap, stamp, e := w.sourceSnapshot(t, id, src.Content, direct)
				if e != nil {
					return e
				}
				if len(items) == 1 {
					c.Bases[id] = target{tr.Branch, snap.Commit}
				}
				if direct {
					c.Branch = "instance-live"
					run.Direct[id] = stamp
					run.Directories[id] = tr.Worktree
				}
				if byID[t.ID] == nil {
					byID[t.ID] = map[string]snapshot{}
					deps[t.ID] = t.Depends
				}
				byID[t.ID][id] = snap
			}
		}
		for _, id := range order {
			c.Tasks = append(c.Tasks, inputTask{id, byID[id], deps[id]})
		}
		blocked := map[string]string{}
		if err := w.filterDisputes(&c, blocked); err != nil {
			return err
		}
		if len(blocked) > 0 {
			return fmt.Errorf("需先解决任务冲突 %v", blocked)
		}
		if len(run.Direct) > 0 && len(run.Direct) < len(need) {
			c.Volatile = run.Direct
		}
		if len(run.Direct) == len(need) {
			run.Code = version{ID: "live-" + fingerprint([]any{c, run.Direct})[:24], Input: c, Heads: map[string]string{}}
			for id, r := range c.Bases {
				run.Code.Heads[id] = r.SHA
			}
		} else {
			v, conf, e := w.compose(c)
			if e != nil {
				return e
			}
			if conf != nil {
				return fmt.Errorf("组合冲突 %s/%s %v，保留原实例，请调整组合", conf.Task, conf.Repo, conf.Paths)
			}
			if e = w.retainPreview(v); e != nil {
				return e
			}
			run.Code = v
		}
	}
	for id := range need {
		if run.Direct[id] == "" {
			run.Directories[id] = "worktrees/integration/" + run.Target.ID + "/" + id
		}
	}
	return nil
}

func (w *workspace) retainPreview(v version) error {
	for _, id := range keys(v.Heads) {
		_, g, e := w.repo(id)
		if e != nil {
			return e
		}
		if _, e = g.run("update-ref", "refs/dev-mgmt/previews/"+v.ID, v.Heads[id]); e != nil {
			return e
		}
	}
	return w.save("state/previews/"+v.ID+".yaml", v)
}
