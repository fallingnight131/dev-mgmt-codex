package dm

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

type applyOpsArgs struct {
	ID       string   `json:"id"`
	Decision string   `json:"decision"`
	Confirm  bool     `json:"confirm"`
	Hosts    []string `json:"hosts"`
}

func applyOperations(w *workspace, in applyOpsArgs) (any, error) {
	if e := w.runtimeOwner(); e != nil {
		return nil, e
	}
	if e := valid(in.ID); e != nil {
		return nil, e
	}
	var d deployment
	if e := w.read("state/operations/deployments/"+in.ID+".yaml", &d); e != nil {
		return nil, e
	}
	if d.ID != in.ID || d.State != "planned" || fingerprint(d.Scope) != d.Key {
		return nil, errors.New("计划已使用、失效或内容异常，需重新计划")
	}
	if d.Planner != w.Actor || d.CLI != Version {
		return nil, errors.New("计划来自其他会话或旧版本，请由当前运维重新计划并核对授权")
	}
	if in.Decision == "cancel" || in.Decision == "defer" {
		d.State = in.Decision
		return d, d.save(w)
	}
	if in.Decision != "" && in.Decision != "apply" {
		return nil, errors.New("无效的部署选择")
	}
	slices.Sort(in.Hosts)
	if len(d.Scope.Prompts) > 0 && (!in.Confirm || !slices.Equal(in.Hosts, d.Scope.Prompts)) {
		return nil, errors.New("REQUIRES_CONFIRMATION 需要本次目标的明确授权，按计划传入全部 hosts")
	}
	if d.Scope.Run != nil {
		return nil, errors.New("子计划不能单独执行")
	}
	if len(d.Scope.Units) > 0 {
		return w.applyInstances(&d)
	}
	if e := w.checkInterrupted(); e != nil {
		return nil, e
	}
	result, e := w.executeDeployment(&d)
	if e != nil {
		return d, e
	}
	return result, nil
}
func (w *workspace) executeDeployment(d *deployment) (result runtimeStatus, err error) {
	d.State = "checking"
	if err = d.save(w); err != nil {
		return result, err
	}
	defer func() {
		if err != nil {
			if d.State == "checking" {
				d.State = "invalidated"
			} else if d.State != "rolled_back" {
				d.State = "failed"
			}
		} else {
			d.State = "complete"
		}
		err = errors.Join(err, d.save(w))
	}()
	expires, e := time.Parse(time.RFC3339Nano, d.Expires)
	if e != nil || time.Now().After(expires) {
		return result, errors.New("计划已过期")
	}
	if frozen, e := w.frozen(); e != nil || frozen && d.Scope.Run == nil {
		return result, errors.New("FROZEN 验收期间禁止切换")
	}
	sc := d.Scope
	spec, a, e := w.executionSpec(sc)
	if e != nil {
		return result, e
	}
	fresh, v, e := w.planScope(sc.Args, spec, a)
	if e != nil {
		return result, e
	}
	if fingerprint(fresh) != d.Key || len(fresh.Blocked) > 0 {
		return result, errors.New("PLAN_CHANGED 目标状态、配置、占用、候选或构建产物已变化")
	}
	previous, e := w.liveRecord(sc.Run)
	if e != nil {
		return result, e
	}
	if (sc.Run == nil || previous.Version != "") && len(previous.Services) > 0 && previous.Profile != spec.Profile {
		return result, errors.New("请先核实并停止此前管理的运行方案")
	}
	d.State = "building"
	if d.Results == nil {
		d.Results = map[string]string{}
	}
	if e = d.save(w); e != nil {
		return result, e
	}
	inputs := map[string]hookInput{}
	for _, id := range sc.Order {
		j := sc.Jobs[id]
		in := hookInput{Service: id, Action: j.Action, Preview: v.ID, Heads: v.Heads, Revision: j.Revision, Previous: j.Before.Revision, Resource: j.Before.Resource, Lease: d.ID, Output: j.Output}
		if j.Build {
			build := in
			build.Action = "build"
			var output buildOutput
			if e = w.hook(spec, build, &output); e != nil {
				return result, e
			}
			if e = w.checkOutput(output); e != nil {
				return result, e
			}
			if e = w.save(buildFile(id, j.Revision), output); e != nil {
				return result, e
			}
			in.Output = &output
			d.Results[id] = "built"
		}
		inputs[id] = in
	}
	if sc.Run != nil && len(sc.Shared) > 0 {
		d.LeaseState = "acquiring"
		if e = d.save(w); e != nil {
			return result, e
		}
	}
	if e = w.leases(spec, sc.Shared, "acquire", "release", d.ID); e != nil {
		if errors.Is(e, errLeaseRefused) && !errors.Is(e, errLeaseUncertain) {
			d.LeaseState = ""
		}
		return result, e
	}
	defer func() {
		if release := w.leases(spec, sc.Shared, "release", "", d.ID); release != nil {
			err = errors.Join(err, release)
			if d.LeaseState != "" {
				d.State = "failed"
			}
		} else if d.LeaseState != "" {
			d.LeaseState = "released"
		}
	}()
	if d.LeaseState != "" {
		d.LeaseState = "held"
		if e = d.save(w); e != nil {
			return result, e
		}
	}
	again, e := w.spec(spec.Profile)
	if e != nil || again.Hash != spec.Hash {
		return result, errors.New("部署前方案已变化")
	}
	for _, id := range sc.Order {
		got, e := w.probe(spec, id)
		if e != nil || got != sc.Jobs[id].Before {
			return result, fmt.Errorf("PLAN_CHANGED 服务 %s 实际状态已变动", id)
		}
		if o := inputs[id].Output; o != nil {
			if e = w.checkOutput(*o); e != nil {
				return result, e
			}
		}
	}
	if sc.Run != nil {
		checked, _, err := w.executionSpec(sc)
		if err != nil || checked.Hash != spec.Hash || fingerprint(checked.Run) != fingerprint(sc.Run) {
			return result, errors.New("PLAN_CHANGED 准备期间内容、资源或运行约束变化，请重新计划")
		}
	}
	prior, e := w.priorPreview(sc.Run, previous)
	if e != nil {
		return result, e
	}
	switched := !sc.Args.Stop && (prior.Current == nil || prior.Current.ID != v.ID)
	d.State = "switching"
	if e = d.save(w); e != nil {
		return result, e
	}
	previousVersion := prior.Current
	result = runtimeStatus{Run: sc.Run, Previous: previous.Version, Profile: spec.Profile, Version: v.ID, Config: spec.Hash, Plan: d.ID, Services: map[string]serviceStatus{}}
	if previous.Version == v.ID && !sc.Args.Stop {
		result.Previous = previous.Previous
	}
	var touched []string
	rollback := func(cause error) error {
		errs := []error{cause}
		if switched && sc.Run != nil {
			if e := w.undoInstance(sc.Run, previous.Run); e != nil {
				errs = append(errs, e)
			}
		} else if switched && previousVersion == nil {
			errs = append(errs, errors.New("首次部署缺少旧预览，已保留新工作树待核对"))
		} else if switched {
			if e := w.publish(&prior, previousVersion); e != nil {
				errs = append(errs, e)
			} else {
				prior.Status = "rolled_back"
				prior.Candidate = v
				prior.Pending = &v.Input
				if e = w.save(previewFile, prior); e != nil {
					errs = append(errs, e)
				}
			}
		}
		for i := len(touched) - 1; i >= 0; i-- {
			id := touched[i]
			in := inputs[id]
			before := sc.Jobs[id].Before
			actual, e := w.probe(spec, id)
			if e == nil && sameResource(actual, before) {
				d.Results[id] = "unchanged"
				continue
			}
			// Another operator can deploy the very same revision. A matching
			// commit alone is not authority to replace their instance.
			replaced := actual.State != "absent" && ((actual.Owner != before.Owner && (sc.Run == nil || before.State != "absent")) || before.Resource != "" && actual.Resource != before.Resource)
			unexpected := actual.State != "absent" && actual.Revision != in.Revision && actual.Revision != in.Previous
			if len(spec.Services[id].Actions["rollback"]) == 0 || e != nil || actual.Occupied || replaced || unexpected {
				d.Results[id] = "manual_recovery"
				errs = append(errs, fmt.Errorf("需要人工核对 %s", id))
				continue
			}
			in.Action = "rollback"
			if e = w.hook(spec, in, nil); e != nil {
				errs = append(errs, e)
				d.Results[id] = "manual_recovery"
				continue
			}
			actual, e = w.probe(spec, id)
			if e != nil || !sameResource(actual, before) {
				errs = append(errs, fmt.Errorf("回退核实失败 %s", id))
				d.Results[id] = "manual_recovery"
				continue
			}
			d.Results[id] = "rolled_back"
		}
		if len(errs) == 1 {
			d.State = "rolled_back"
		} else {
			for _, id := range touched {
				item := previous.Services[id]
				item.State = "unknown"
				if previous.Services == nil {
					previous.Services = map[string]serviceStatus{}
				}
				previous.Services[id] = item
			}
			if sc.Run == nil {
				errs = append(errs, w.save(endpointsFile, previous))
			}
		}
		return errors.Join(errs...)
	}
	if switched && sc.Run != nil {
		if e = w.installInstance(sc.Run, previous.Run); e != nil {
			return result, rollback(e)
		}
	} else if switched {
		if prior.Candidate == nil || fingerprint(prior.Candidate) != fingerprint(v) {
			return result, errors.New("候选已变化")
		}
		if e = w.publish(&prior, v); e != nil {
			// The final transition receipt can fail after the preview switch
			// committed. In that case the previous preview must be restored.
			if prior.Current != nil && prior.Current.ID == v.ID {
				return result, rollback(e)
			}
			return result, e
		}
	}
	for _, id := range sc.Order {
		in := inputs[id]
		j := sc.Jobs[id]
		if j.Action != "reuse" {
			touched = append(touched, id)
			d.Results[id] = "applying"
			if e = d.save(w); e != nil {
				return result, rollback(e)
			}
			if e = w.hook(spec, in, nil); e != nil {
				return result, rollback(e)
			}
		}
		after, e := w.probe(spec, id)
		if e != nil {
			return result, rollback(e)
		}
		if sc.Args.Stop {
			if spec.Services[id].Update != "reuse" && after.State != "absent" {
				return result, rollback(fmt.Errorf("服务 %s 未停止", id))
			}
			d.Results[id] = j.Action
			continue
		}
		if after.State != "healthy" || after.Revision != j.Revision {
			return result, rollback(fmt.Errorf("服务 %s 版本或健康检查失败", id))
		}
		managed := j.Action != "reuse" || previous.Services[id].Managed && previous.Services[id].Resource == after.Resource
		if spec.Services[id].Update == "reuse" {
			managed = false
		}
		result.Services[id] = serviceStatus{Resource: after.Resource, Managed: managed, State: after.State, Revision: after.Revision, Target: j.Host, URL: after.URL, At: now()}
		d.Results[id] = j.Action
	}
	if sc.Args.Stop {
		result.Version = ""
	}
	if sc.Run != nil {
		result.recordVerification(sc, previous)
		if e = w.saveLive(result); e != nil {
			return result, rollback(e)
		}
	} else if e, undoErr := w.publishRuntime(result); e != nil {
		err = rollback(e)
		if undoErr != nil {
			d.State = "failed"
			err = errors.Join(err, undoErr)
		}
		return result, err
	}
	return result, nil
}
func sameResource(a, b probe) bool {
	if a.State == "absent" && b.State == "absent" {
		return true
	}
	return a.State == b.State && a.Resource == b.Resource && a.Revision == b.Revision && a.Owner == b.Owner && a.URL == b.URL
}
func (w *workspace) autoUpdate() error {
	var live runtimeStatus
	if e := optional(w.read(endpointsFile, &live)); e != nil {
		return e
	}
	if len(live.Services) == 0 {
		return nil
	}
	spec, a, e := w.trusted(live.Profile)
	if e != nil {
		return e
	}
	if !a.Automatic {
		return nil
	}
	sc, _, e := w.planScope(opsPlanArgs{Profile: live.Profile}, spec, a)
	if e != nil {
		return e
	}
	if len(sc.Blocked) > 0 || len(sc.Prompts) > 0 {
		return nil
	}
	changed := sc.Current != sc.Version
	for _, j := range sc.Jobs {
		changed = changed || j.Action != "reuse"
	}
	if !changed {
		return nil
	}
	d := w.newDeployment(sc)
	_, e = w.executeDeployment(&d)
	return e
}
