package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Keep one desktop watcher per workspace. Subscription changes after start or
// stop only affect future runs; an old integration list cannot take over.
func (w *workspace) watchSources(live instances) ([]string, error) {
	dirs := []string{meta + "/operations"}
	for _, id := range keys(live) {
		r := live[id]
		if r.Version == "" || !r.Run.Target.Watch {
			continue
		}
		for _, item := range r.Run.Code.Input.Tasks {
			for _, repo := range keys(item.Repos) {
				if valid(item.ID, repo) != nil {
					return nil, errors.New("监听范围含无效任务或仓库")
				}
				dirs = append(dirs, "worktrees/tasks/"+item.ID+"/"+repo)
			}
		}
	}
	if len(live) == 0 {
		sel, e := w.selected()
		if e != nil {
			return nil, e
		}
		for _, item := range sel.Tasks {
			if !item.Enabled {
				continue
			}
			t, e := w.task(item.ID)
			if e != nil {
				return nil, e
			}
			for _, repo := range keys(t.Repos) {
				dirs = append(dirs, "worktrees/tasks/"+item.ID+"/"+repo)
			}
		}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs), nil
}
func affectedRun(r *instanceRun, dirty map[string]bool) bool {
	if len(dirty) == 0 {
		return true
	}
	for _, src := range r.Code.Input.Tasks {
		for repo := range src.Repos {
			if dirty["worktrees/tasks/"+src.ID+"/"+repo] {
				return true
			}
		}
	}
	return false
}

func (w *workspace) watchInstances(live instances, state *watcherState, dirty map[string]bool) error {
	prior := state.Instances
	state.Instances = map[string]string{}
	state.Status = "idle"
	var failed []string
	for _, id := range keys(live) {
		r := live[id]
		if r.Version == "" || !r.Run.Target.Watch {
			continue
		}
		if !affectedRun(r.Run, dirty) && prior[id] != "" {
			state.Instances[id] = prior[id]
			state.Status = "watching"
			continue
		}
		status, e := w.updateInstance(r)
		if e != nil {
			failed = append(failed, fmt.Sprintf("%s: %s", id, e))
			status = "blocked"
		}
		state.Instances[id] = status
		state.Status = "watching"
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, ", "))
	}
	return nil
}
func (w *workspace) updateInstance(r runtimeStatus) (string, error) {
	t := r.Run.Target
	active, e := w.activeInstance()
	if e != nil {
		return "", e
	}
	if r.Hold != "" || active == t.ID || active == "legacy" {
		return "frozen", nil
	}
	_, a, e := w.trusted(t.Profile)
	if e != nil {
		return "", e
	}
	if !a.Automatic {
		return "review", nil
	}
	sc, e := w.planInstances(opsPlanArgs{Action: "update", Targets: []runTarget{{ID: t.ID}}})
	if e != nil {
		return "", e
	}
	if len(sc.Blocked) > 0 || len(sc.Prompts) > 0 {
		return "review", nil
	}
	unit := sc.Units[0]
	changed := unit.Current != unit.Version
	for _, j := range unit.Jobs {
		changed = changed || j.Action != "reuse"
	}
	if !changed {
		return "unchanged", nil
	}
	d := w.newDeployment(unit)
	_, e = w.executeDeployment(&d)
	return "updated", e
}
