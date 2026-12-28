package dm

import "errors"

type entryArgs struct {
	ID      string `json:"instance_id"`
	Service string `json:"service"`
	Task    string `json:"task"`
	Repo    string `json:"repo"`
}

// "watch" only denotes a project's own live development server. Its
// reported directory is compared with the registered checkout on every read.
func watchMatches(p probe, s service, r *instanceRun) bool {
	if s.Launch != "watch" {
		return true
	}
	if r == nil || len(s.Build) == 0 {
		return false
	}
	root := s.Build[0]
	return r.Direct[root] != "" && p.Directory == r.Directories[root]
}
func serviceEntry(w *workspace, a entryArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	r := live[a.ID]
	rec, ok := r.Services[a.Service]
	if !ok || r.Version == "" || rec.State != "healthy" {
		return nil, errors.New("未登记该服务的可用入口")
	}
	spec, e := w.boundSpec(r.Run, r.Config)
	if e != nil {
		return nil, e
	}
	svc := spec.Services[a.Service]
	if len(svc.Build) == 0 {
		return nil, errors.New("请指定由工作区运行的页面服务")
	}
	root := svc.Build[0]
	if a.Task != "" || a.Repo != "" {
		if valid(a.Task, a.Repo) != nil || a.Repo != root || r.Run.Direct[root] == "" || r.Run.Directories[root] != "worktrees/tasks/"+a.Task+"/"+a.Repo {
			return nil, errors.New("WRONG_WORKTREE 入口未跟随指定工作树，请核对实例和页面来源")
		}
		t, e := w.task(a.Task)
		if e != nil {
			return nil, e
		}
		if _, e = w.checkout(t, a.Repo, false); e != nil {
			return nil, e
		}
	}
	p, e := w.probe(spec, a.Service)
	if e != nil {
		return nil, e
	}
	if p.State != "healthy" || p.URL == "" || p.URL != rec.URL || !rec.matches(p) || !watchMatches(p, svc, r.Run) {
		return nil, errors.New("入口、服务版本或实际目录已变化，请核实现场")
	}
	return Object{"url": p.URL, "worktree": r.Run.Directories[root], "live": svc.Launch == "watch", "dependencies": spec.dependencies(a.Service), "revision": p.Revision, "instance_id": a.ID, "page_verified": false}, nil
}
