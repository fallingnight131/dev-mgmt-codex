package dm

import (
	"errors"
	"strings"
	"time"
)

func buildTask(dir, repo string) string {
	if parts := strings.Split(dir, "/"); len(parts) == 4 && parts[0] == "worktrees" && parts[1] == "tasks" && parts[3] == repo {
		return parts[2]
	}
	return ""
}

// A valid build receipt is not a successful cutover. Keep the claims of
// earlier versions for rollback until operations explicitly retires them.
func (w *workspace) prepareOutput(spec opsSpec, in hookInput, out *buildOutput) error {
	s := spec.Services[in.Service]
	var a *buildAttempt
	if r := s.Resolved; r != nil && spec.Run != nil && s.Launch == "artifact" && spec.Run.Direct[r.Repo] != "" {
		dir := spec.Run.Directories[r.Repo]
		if owner := buildTask(dir, r.Repo); owner != "" {
			root, e := w.path(dir)
			if e != nil {
				return e
			}
			cwd, e := runPath(root, r.Cwd)
			if e != nil {
				return e
			}
			resolved, e := r.resolve(owner, &envArgs{}, nil)
			if e != nil {
				return e
			}
			a = &buildAttempt{id: s.Recipe, operation: spec.Run.Target.ID + "/" + in.Service, source: fingerprint(r), task: owner, dir: cwd, recipe: resolved}
			if e = a.start(w); e != nil {
				return e
			}
		}
	}
	start := time.Now()
	err := w.hook(spec, in, out)
	if err == nil {
		err = w.checkOutput(*out)
	}
	if a != nil {
		_, _, err = a.finish(w, Object{"elapsed_ms": time.Since(start).Milliseconds()}, 0, err)
	}
	return err
}

// A trusted adapter receives the same settings as run. Never point an
// integrated checkout at one contributor's private output directory.
func (w *workspace) opsRecipe(s service, dirs, env map[string]string) (buildRecipe, func(), error) {
	var a envArgs
	recipe := *s.Resolved
	taskID := buildTask(dirs[recipe.Repo], recipe.Repo)
	r, e := recipe.resolve(taskID, &a, nil)
	if e != nil {
		return r, nil, e
	}
	release := func() {}
	if a.Cache != "" {
		entries, err := w.cacheBook()
		if err != nil || entries[a.Cache].Task != "" && entries[a.Cache].Task != taskID {
			return r, nil, errors.New("运行方案与编译缓存的归属不匹配")
		}
		if e = w.bindCache(a, taskID, env); e != nil {
			return r, nil, e
		}
		release, e = w.lock("cache-" + fingerprint(a.Cache))
		if e != nil {
			return r, nil, e
		}
	}
	r.overlay(s.Recipe, env)
	return r, release, nil
}
