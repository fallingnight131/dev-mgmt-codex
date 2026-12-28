package dm

import (
	"errors"
	"fmt"
	"slices"
)

func (w *workspace) liveRecord(run *instanceRun) (runtimeStatus, error) {
	if run != nil {
		live, e := w.instances()
		return live[run.Target.ID], e
	}
	var old runtimeStatus
	e := optional(w.read(endpointsFile, &old))
	return old, e
}

func (w *workspace) saveLive(r runtimeStatus) error {
	live, e := w.instances()
	if e != nil {
		return e
	}
	live[r.Run.Target.ID] = r
	return w.save(instancesFile, live)
}

func (w *workspace) prepareInstance(t runTarget, stop, restart bool, live instances, active map[string]bool) (opsSpec, trust, []resourceIssue, error) {
	return w.prepareTarget(t, stop, restart, false, live, active)
}
func (w *workspace) prepareTarget(t runTarget, stop, restart, switching bool, live instances, active map[string]bool) (opsSpec, trust, []resourceIssue, error) {
	s, a, e := w.trusted(t.Profile)
	if e != nil {
		return s, a, nil, e
	}
	need, e := s.inputsFor(t)
	if e != nil {
		return s, a, nil, e
	}
	if !stop {
		if err := s.requireRuntimes(); err != nil {
			return s, a, nil, err
		}
	}
	if len(need) == 0 {
		return s, a, nil, errors.New("SETUP_REQUIRED 请为所选实例配置工作区服务，先 ops discover，禁止直接调用历史脚本")
	}
	old := live[t.ID]
	if switching {
		if old.Run == nil || len(old.Run.Direct) == 0 || t.Fixed || old.Profile != t.Profile || !slices.Equal(t.Services, old.Run.Target.Services) {
			return s, a, nil, errors.New("切换工作树需要相同的本地运行方案及服务范围")
		}
	}
	if old.Version != "" && (old.Config != s.Hash || !switching && fingerprint(old.Run.Target) != fingerprint(t)) {
		return s, a, nil, errors.New("实例绑定或配置已变化，请先核实原运行方案")
	}
	if old.Hold != "" || active["legacy"] || active[t.ID] {
		return s, a, nil, fmt.Errorf("FROZEN 实例 %s 已由人工联调或验收占用", t.ID)
	}
	s.Run = &instanceRun{Target: t, Direct: map[string]string{}, Directories: map[string]string{}, Ports: map[string]int{}}
	issues := live.assignResources(&s, active)
	if len(issues) > 0 {
		return s, a, issues, nil
	}
	if old.Version != "" && (fingerprint(old.Run.Ports) != fingerprint(s.Run.Ports) || !slices.Equal(old.Run.Claims, s.Run.Claims)) {
		return s, a, nil, errors.New("端口或资源记录与原运行方案不一致")
	}
	if stop || restart && old.Version != "" && len(old.Run.Direct) == 0 {
		if old.Version == "" {
			return s, a, nil, errors.New("实例已停止")
		}
		s.Run = old.Run
		return s, a, nil, nil
	}
	if s.needsBuild() {
		s.Run.Target.Fixed = true
	}
	if t.Watch && (s.Run.Target.Fixed || t.Source.Kind != "worktrees" || t.Source.Content != "working") {
		return s, a, nil, errors.New("仅工作树实时运行可开启监听")
	}
	e = w.instanceCode(s.Run, need)
	if switching && e == nil && len(s.Run.Direct) != len(need) {
		return s, a, nil, errors.New("新目标无法直接运行，请单独准备固定版本")
	}
	s.Run.Target = t
	return s, a, nil, e
}

// One parent plan reserves the full set before touching a service. Each child
// then goes through the same checked deploy/rollback path as legacy profiles.
func (w *workspace) planInstances(a opsPlanArgs) (scope, error) {
	if a.Restart == nil {
		a.Restart = []string{}
	}
	sc := scope{Args: a, Jobs: map[string]job{}, Tasks: []string{}, Order: []string{}, Prompts: []string{}, Shared: []string{}, Blocked: []string{}}
	if e := w.checkLegacyServices(); e != nil {
		return sc, e
	}
	if e := w.checkInterrupted(); e != nil {
		return sc, e
	}
	live, e := w.instances()
	if e != nil {
		return sc, e
	}
	targets, e := w.resolveTargets(a, live)
	if e != nil {
		return sc, e
	}
	active, e := w.activeInstance()
	if e != nil {
		return sc, e
	}
	for index, t := range targets {
		unit := opsPlanArgs{Profile: t.Profile, Stop: a.Action == "stop", Action: a.Action, Only: a.Only, Compatible: a.Compatible, Delegate: a.Delegate}
		if (unit.Action == "start" || unit.Action == "") && live[t.ID].Version != "" && (len(a.Targets) == 0 || a.Targets[index].Source.Kind == "") {
			unit.Action = "restore"
		}
		s, trust, issues, e := w.prepareTarget(t, unit.Stop, unit.keepVersion(), unit.Action == "switch", live, active)
		if e != nil {
			return sc, e
		}
		if len(issues) > 0 {
			sc.Issues = append(sc.Issues, issues...)
			for _, i := range issues {
				sc.Blocked = append(sc.Blocked, fmt.Sprintf("%s 与 %s 争用 %s/%s", t.ID, i.Owner, i.Resource.Kind, i.Resource.Key))
			}
			continue
		}
		if e = unit.validateSelection(s, live[t.ID]); e != nil {
			return sc, e
		}
		if a.Action == "restart" {
			for _, n := range s.Order {
				if s.Services[n].Update != "reuse" && unit.selected(n, s.Services[n]) && live[t.ID].Services[n].State != "stopped" {
					unit.Restart = append(unit.Restart, n)
				}
			}
		}
		if prev := live[t.ID]; prev.Version != "" && prev.Run.Code.ID != s.Run.Code.ID {
			if e = w.verifyInstance(prev.Run); e != nil {
				return sc, e
			}
		}
		one, _, err := w.planScope(unit, s, trust)
		if err != nil {
			return sc, err
		}
		if !unit.Stop {
			if sc.Reuse == nil {
				sc.Reuse = map[string]reuseAdvice{}
			}
			advice := adviseReuse(s, t, live, one.Structure, profileReview{Trusted: true})
			sc.Reuse[t.ID] = advice
			if advice.State == "structure_changed" {
				for _, n := range s.Order {
					if b := s.Placements[n]; b.Source == "workspace" {
						sc.Prompts = append(sc.Prompts, b.Host)
					}
				}
			}
		}
		sc.Units = append(sc.Units, one)
		sc.Order = append(sc.Order, t.ID)
		sc.Blocked = append(sc.Blocked, one.Blocked...)
		sc.Prompts = append(sc.Prompts, one.Prompts...)
		live[t.ID] = runtimeStatus{Version: one.Version, Run: s.Run}
	}
	slices.Sort(sc.Prompts)
	sc.Prompts = slices.Compact(sc.Prompts)
	return sc, nil
}

func (w *workspace) checkLegacyServices() error {
	old, e := w.liveRecord(nil)
	if e != nil {
		return e
	}
	if old.Version != "" || len(old.Services) > 0 {
		return errors.New("原运行方案仍在使用，先确认交接，保留此前管理的服务")
	}
	return nil
}

func (w *workspace) executionSpec(sc scope) (opsSpec, trust, error) {
	if sc.Run == nil {
		return w.trusted(sc.Args.Profile)
	}
	if e := w.checkLegacyServices(); e != nil {
		return opsSpec{}, trust{}, e
	}
	live, e := w.instances()
	if e != nil {
		return opsSpec{}, trust{}, e
	}
	active, e := w.activeInstance()
	if e != nil {
		return opsSpec{}, trust{}, e
	}
	spec, a, conflicts, e := w.prepareTarget(sc.Run.Target, sc.Args.Stop, sc.Args.keepVersion(), sc.Args.Action == "switch", live, active)
	if len(conflicts) > 0 {
		e = errors.New("PLAN_CHANGED 资源占用已变化")
	}
	return spec, a, e
}

func (w *workspace) selectVersion(in opsPlanArgs, s opsSpec, sc *scope) (*version, error) {
	if s.Run != nil {
		return &s.Run.Code, nil
	}
	if !in.Stop || len(in.Restart) > 0 {
		return nil, errors.New("ON_DEMAND_REQUIRED 请通过 ops resolve 和 targets 明确选择运行实例，旧方案仅可停止已登记服务")
	}
	if e := w.checkInterrupted(); e != nil {
		return nil, e
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	for _, r := range live {
		if r.Version != "" {
			return nil, errors.New("已有独立实例，旧版计划不能接管")
		}
	}
	p, e := w.preview()
	if e != nil {
		return nil, e
	}

	old, e := w.liveRecord(nil)
	if e != nil || old.Profile != s.Profile || p.Current == nil || old.Version == "" || old.Version != p.Current.ID || old.Config != s.Hash {
		return nil, errors.New("请核对原运行方案、服务及停止范围")
	}
	if e = w.verifyVersion(p.Current); e != nil {
		return nil, e
	}
	sc.Current = p.Current.ID
	return p.Current, nil
}
