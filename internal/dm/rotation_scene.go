package dm

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

type rotationScene struct {
	Digest      string
	Memory      int
	Facts       []string
	Figures     []string
	PictureGaps bool
	Owned       []string
	Trees       []string
	Experiments []experiment
}

func (w *workspace) rotationEntries(dir string) ([]os.DirEntry, error) {
	p, e := w.db(dir)
	if e != nil {
		return nil, e
	}
	// On Windows, reading a regular file as a directory can look like
	// an empty result. Fail closed if state was replaced or corrupted.
	info, e := os.Lstat(p)
	if errors.Is(e, fs.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("交接状态目录异常 %s", dir)
	}
	return os.ReadDir(p)
}

// Long-running processes and external editors must also be checked by the
// desktop. The workspace lock alone cannot prove that a writer has exited.
func (w *workspace) rotationSafety(x session) error {
	if e := w.runIdle(x.ID); e != nil {
		return e
	}
	frozen, e := w.frozen()
	if e != nil {
		return e
	}
	if frozen {
		return errors.New("验收批次尚未释放")
	}
	files, e := w.rotationEntries("state/operations/deployments")
	if e != nil {
		return e
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".yaml") {
			continue
		}
		var d struct{ State string }
		if e = w.read("state/operations/deployments/"+file.Name(), &d); e != nil {
			return e
		}
		if slices.Contains([]string{"checking", "building", "switching", "rolling_back"}, d.State) {
			return errors.New("构建、部署或回滚尚未结束，请先核对现场")
		}
	}
	disputes, e := w.disputes()
	if e != nil {
		return e
	}
	for _, d := range disputes {
		if d.State != "pending" {
			continue
		}
		for _, opt := range d.Report.Options {
			if x.Role == "primary" || x.Role == "operations" || opt.Task == x.Task {
				return errors.New("请先处理或明确暂缓当前冲突")
			}
		}
	}
	return nil
}

// Only an explicit handoff preflight inspects the owned worktrees.
func (w *workspace) promptSafety(x session) error {
	if e := w.rotationSafety(x); e != nil {
		return e
	}
	if x.Task == "" {
		return nil
	}
	t, e := w.task(x.Task)
	if e != nil {
		return e
	}
	if !rotationTaskReady(t) {
		return errors.New("当前任务尚未就绪或正在回收")
	}
	for id, tr := range t.Repos {
		if tr.Owner != x.ID {
			continue
		}
		if e = w.rotationRecovery(x.Task, id); e != nil {
			return e
		}
		if tr.Parked == "" {
			g, e := w.checkout(t, id, false)
			if e != nil {
				return e
			}
			if e = g.idle(); e != nil {
				return e
			}
		}
	}
	return nil
}

func rotationTaskReady(t task) bool {
	return openTask(t) && (t.State != "pending" || len(t.Repos) == 0)
}
func (w *workspace) rotationRecovery(taskID, id string) error {
	if err := w.nativeIdle(taskID, id); err != nil {
		return err
	}
	var state recovery
	if e := optional(w.read(recoveryName(taskID, id), &state)); e != nil {
		return e
	}
	if state.Phase != "" && state.Phase != "verified" {
		return errors.New("请先恢复任务中断操作")
	}
	return nil
}
func rotationTree(g git) (string, error) {
	if e := g.idle(); e != nil {
		return "", e
	}
	head, e := g.rev("HEAD")
	if e != nil {
		return "", e
	}
	changes, e := g.changes()
	if e != nil {
		return "", e
	}
	return fingerprint([]string{head, changes}), nil
}

// Capture only hashes and verified relative paths. Never stage or stash
// files, create a preview commit, or restart a service to inspect a handoff.
func (w *workspace) rotationScene(x session) (rotationScene, error) {
	var scene rotationScene
	if e := w.rotationSafety(x); e != nil {
		return scene, e
	}
	evidence := Object{}
	repos := slices.Clone(x.Repositories)
	if x.Task != "" {
		t, e := w.task(x.Task)
		if e != nil {
			return scene, e
		}
		if !rotationTaskReady(t) {
			return scene, errors.New("当前任务尚未就绪或正在回收")
		}
		evidence["task"] = t
		if x.Role == "development" {
			repos = nil
		} // Compute current ownership from the task, not a legacy binding.
		for _, id := range keys(t.Repos) {
			tr := t.Repos[id]
			if tr.Owner != x.ID {
				continue
			}
			if x.Role != "development" || tr.Retired {
				return scene, errors.New("任务工作树的负责人或状态异常")
			}
			if e = w.rotationRecovery(x.Task, id); e != nil {
				return scene, e
			}
			scene.Owned = append(scene.Owned, id)
			repos = append(repos, id)
			if tr.Parked != "" {
				continue
			}
			g, e := w.checkout(t, id, false)
			if e != nil {
				return scene, e
			}
			stamp, e := rotationTree(g)
			if e != nil {
				return scene, e
			}
			scene.Trees = append(scene.Trees, tr.Worktree)
			evidence[tr.Worktree] = stamp
		}
	}
	if x.Role == "primary" || x.Role == "operations" {
		tasks, e := w.tasks()
		if e != nil {
			return scene, e
		}
		evidence["tasks"] = tasks
		for _, file := range []string{acceptanceFile, endpointsFile, instancesFile, "state/operations/resources.yaml", "state/operations/active-profile.yaml"} {
			var v Object
			if e = optional(w.read(file, &v)); e != nil {
				return scene, e
			}
			evidence[file] = v
		}
	}
	configs := []string{"workspace.yaml", "repositories.yaml", "conventions.yaml"}
	if x.Role == "operations" || x.Role == "primary" {
		configs = append(configs, "services.yaml", "environments.yaml")
	}
	for _, file := range configs {
		path, e := w.db(file)
		if e != nil {
			return scene, e
		}
		if !exists(path) {
			continue
		}
		hash, e := sumFile(path)
		if e != nil {
			return scene, e
		}
		evidence[file] = hash
	}
	experiments, e := w.ownedExperiments(x.ID)
	if e != nil {
		return scene, e
	}
	for _, ex := range experiments {
		p, e := w.path(ex.Worktree)
		if e != nil {
			return scene, e
		}
		_, original, e := w.repo(ex.Repo)
		if e != nil {
			return scene, e
		}
		g, e := linked(p, original, "")
		if e != nil {
			return scene, e
		}
		stamp, e := rotationTree(g)
		if e != nil {
			return scene, e
		}
		scene.Trees = append(scene.Trees, ex.Worktree)
		repos = append(repos, ex.Repo)
		evidence[ex.Worktree] = []any{ex, stamp}
	}
	scene.Experiments = experiments
	idx, e := w.memoryIndex()
	if e != nil {
		return scene, e
	}
	if e = idx.recheck(w); e != nil {
		return scene, e
	}
	scene.Memory = idx.Version
	for _, id := range keys(idx.Records) {
		m := idx.Records[id]
		if !slices.Contains([]string{"active", "pending", "stale"}, m.State) {
			continue
		}
		if x.Task != "" && strings.HasPrefix(m.Fact.Scope, "task/") && m.Fact.Scope != "task/"+x.Task {
			continue
		}
		if len(repos) > 0 && strings.HasPrefix(m.Fact.Scope, "repo/") && !slices.Contains(repos, strings.TrimPrefix(m.Fact.Scope, "repo/")) {
			continue
		}
		scene.Facts = append(scene.Facts, fmt.Sprintf("- %s @%d (%s, %s) · %s/%s", id, m.Revision, m.State, m.Fact.Scope, meta, m.path()))
		evidence["memory/"+id] = m
	}
	pictures, e := w.pictureHandover(x)
	if e != nil {
		return scene, e
	}
	if len(pictures.lines) > 0 {
		scene.Figures = pictures.lines
		scene.PictureGaps = pictures.gaps
		evidence["figures"] = pictures.digest
	}
	evidence["session"] = x
	scene.Digest = fingerprint(evidence)
	return scene, nil
}

func (w *workspace) ownedExperiments(owner string) ([]experiment, error) {
	const root = "local/experiments"
	dirs, e := w.rotationEntries(root)
	if e != nil {
		return nil, e
	}
	var active []experiment
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		dir := root + "/" + d.Name()
		files, e := w.rotationEntries(dir)
		if e != nil {
			return nil, e
		}
		for _, file := range files {
			if !strings.HasSuffix(file.Name(), ".yaml") {
				continue
			}
			var item experiment
			if e = w.read(dir+"/"+file.Name(), &item); e != nil {
				return nil, e
			}
			if item.Owner != owner || item.State == "closed" {
				continue
			}
			if item.ID != d.Name() || file.Name() != item.Repo+".yaml" || item.State != "active" || valid(item.ID, item.Repo) != nil || item.Worktree != "worktrees/experiments/"+item.ID+"/"+item.Repo {
				return nil, errors.New("实验工作树未就绪或登记异常")
			}
			active = append(active, item)
		}
	}
	return active, nil
}
