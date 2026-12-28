package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
)

func (a opsPlanArgs) resumeCandidate(live instances) opsPlanArgs {
	if len(a.Targets) > 0 || a.Action != "restore" && a.Action != "start" {
		return a
	}
	var id string
	for k, r := range live {
		if r.Version == "" || r.Run == nil {
			continue
		}
		if id != "" {
			return a
		}
		id = k
	}
	if id != "" {
		a.Targets = []runTarget{{ID: id}}
	}
	return a
}
func (a opsPlanArgs) keepVersion() bool {
	return a.Action == "restore" || a.Action == "restart" || len(a.Restart) > 0
}
func (j *job) retain(rec serviceStatus, version string) {
	j.Source = rec.Source
	if j.Source == "" {
		j.Source = version
	}
	j.Revision, j.BuildKey = rec.Revision, rec.BuildKey
	if j.Retained {
		j.Note = "保留原服务版本，未更新到本次来源"
	}
}
func (a opsPlanArgs) selected(id string, s service) bool {
	if len(a.Only) > 0 {
		return slices.Contains(a.Only, id)
	}
	return a.Stop || a.Action == "restore" || !s.Persistent
}
func (a opsPlanArgs) validateSelection(s opsSpec, old runtimeStatus) error {
	seen := map[string]bool{}
	if old.Version != "" && a.Action == "switch" && a.Delegate {
		return errors.New("切换其他任务的工作树由运维执行")
	}
	if len(a.Only) > 0 && old.Version == "" {
		return errors.New("首次运行请用目标 services 选择服务及所需依赖")
	}
	for _, name := range a.Only {
		if seen[name] || !slices.Contains(s.Order, name) || s.Services[name].Update == "reuse" {
			return fmt.Errorf("未知、重复或外部服务 %s", name)
		}
		seen[name] = true
	}
	for _, id := range s.Order {
		b := s.Placements[id]
		host := s.Hosts[b.Host]
		svc := s.Services[id]
		if svc.Launch == "watch" && !a.Stop && (s.Run == nil || len(svc.Build) == 0 || s.Run.Direct[svc.Build[0]] == "") {
			return fmt.Errorf("%s 需要真实开发目录，固定副本或组合版本请改用固定运行入口", id)
		}
		if a.Delegate && (host.Kind != "local" || host.Shared || b.Source != "workspace" && b.Source != "existing") {
			return errors.New("本次代办仅适用于本机非共享实例")
		}
		if a.Stop && len(a.Only) > 0 && !seen[id] && old.Services[id].State != "stopped" {
			for _, dep := range s.Services[id].Deps {
				if seen[dep] {
					return fmt.Errorf("%s 仍依赖 %s，请核实停止范围", id, dep)
				}
			}
		}
	}
	return nil
}
func (w *workspace) executorFor(a opsPlanArgs) error {
	if !a.Delegate {
		return w.runtimeOwner()
	}
	if e := w.checkTransfer(); e != nil {
		return e
	}
	if len(a.Targets) != 1 || !validInstanceID(a.Targets[0].ID) || a.Request == "" || valid(a.Request) != nil || a.Action == "" {
		return errors.New("本次代办需指定唯一实例、动作及 request_id")
	}
	if e := w.require("primary", "development", "operations"); e != nil {
		return e
	}
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return e
	}
	b, e := w.rotations()
	if e != nil {
		return e
	}
	if b.frozen(w.Actor) || b.frozen(s.Operations.ID) {
		return errors.New("交接期间暂停代办")
	}
	return nil
}

// Only top-level plans have request IDs. A missing pointer leaves an
// unexecutable plan behind, never an action that can be applied twice.
type requestRef struct{ ID, Key string }

func requestFile(id string) string { return "state/operations/requests/" + fingerprint(id) + ".yaml" }
func (w *workspace) requestPlan(id string) (*deployment, error) {
	var ref requestRef
	if e := w.read(requestFile(id), &ref); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	var d deployment
	if valid(ref.ID) != nil || w.read("state/operations/deployments/"+ref.ID+".yaml", &d) != nil || d.ID != ref.ID || d.Scope.Args.Request != id || d.Key != ref.Key || d.Key != fingerprint(d.Scope) {
		return nil, errors.New("请求记录异常，请核对原回执")
	}
	return &d, nil
}

func (w *workspace) existingRequest(a opsPlanArgs) (*deployment, error) {
	if valid(a.Request) != nil {
		return nil, errors.New("请求编号无效")
	}
	d, e := w.requestPlan(a.Request)
	if d == nil || e != nil {
		return nil, e
	}
	if a.Restart == nil {
		a.Restart = []string{}
	}
	if fingerprint(d.Scope.Args) != fingerprint(a) {
		return d, errors.New("同一请求编号已绑定其他参数或执行方，请沿用原请求")
	}
	return d, nil
}
