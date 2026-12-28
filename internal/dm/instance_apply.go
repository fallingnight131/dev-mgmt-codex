package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func (w *workspace) applyInstances(d *deployment) (any, error) {
	when, e := time.Parse(time.RFC3339Nano, d.Expires)
	if e != nil || time.Now().After(when) {
		return nil, errors.New("实例计划已过期")
	}
	fresh, e := w.planInstances(d.Scope.Args)
	if e != nil {
		return nil, e
	}
	if fingerprint(fresh) != d.Key || len(fresh.Blocked) > 0 {
		return nil, errors.New("PLAN_CHANGED 来源、方案、资源或服务发生变化")
	}
	d.State = "applying"
	if e = d.save(w); e != nil {
		return nil, e
	}
	done := instances{}
	for index, sc := range fresh.Units {
		child := w.newDeployment(sc)
		id := sc.Run.Target.ID
		d.Results[id] = child.ID
		if e = d.save(w); e != nil {
			return nil, e
		}
		r, err := w.executeChecked(&child, index == 0)
		if err != nil {
			d.State = "partial"
			return d, errors.Join(fmt.Errorf("实例 %s 失败，已成功 %v，核对 %s (%s): %w", id, keys(done), child.ID, child.State, err), d.save(w))
		}
		done[id] = r
	}
	d.State = "complete"
	return Object{"id": d.ID, "state": d.State, "instances": done}, d.save(w)
}

// Incomplete children are authoritative. A parent contains no side effects of
// its own and cannot be replayed after a partial success or a process crash.
func (w *workspace) pendingInstances() (map[string]deployment, error) {
	return w.instanceOperations(false)
}
func (w *workspace) instanceOperations(plans bool) (map[string]deployment, error) {
	list, e := w.rotationEntries("state/operations/deployments")
	if e != nil {
		return nil, e
	}
	m := map[string]deployment{}
	for _, item := range list {
		if !strings.HasSuffix(item.Name(), ".yaml") {
			continue
		}
		var d deployment
		if e = w.read("state/operations/deployments/"+item.Name(), &d); e != nil {
			return nil, e
		}
		expires, _ := time.Parse(time.RFC3339Nano, d.Expires)
		if plans && len(d.Scope.Units) > 0 && d.State == "planned" && time.Now().Before(expires) ||
			d.Scope.Run != nil && slices.Contains([]string{"checking", "building", "switching", "failed"}, d.State) {
			if valid(d.ID) != nil || d.ID+".yaml" != item.Name() || d.Key != fingerprint(d.Scope) || d.Scope.Run != nil && !validRun(d.Scope.Run) {
				return nil, errors.New("实例恢复记录不一致")
			}
			m[d.ID] = d
		}
	}
	return m, nil
}
func (w *workspace) checkInterrupted() error {
	m, e := w.pendingInstances()
	if len(m) > 0 {
		return fmt.Errorf("请先用 ops recover 核对未完成操作 %v", keys(m))
	}
	return e
}

type instanceRecoveryArgs struct {
	ID      string `json:"id"`
	Confirm bool   `json:"confirm"`
}

// Reconcile a crash by observation. Never rerun start, stop, or rollback based
// on a missing receipt. Mixed versions require operator intervention.
func recoverInstances(w *workspace, in instanceRecoveryArgs) (any, error) {
	if e := w.runtimeOwner(); e != nil {
		return nil, e
	}
	pending, e := w.pendingInstances()
	if e != nil {
		return nil, e
	}
	if in.ID == "" {
		return Object{"pending": keys(pending)}, nil
	}
	d, ok := pending[in.ID]
	if !ok {
		return nil, errors.New("未找到待恢复的操作")
	}
	if e = approval(in.Confirm); e != nil {
		return nil, e
	}
	sc := d.Scope
	run := sc.Run
	old, e := w.liveRecord(run)
	if e != nil {
		return nil, e
	}
	spec, e := w.boundSpec(run, sc.Config)
	if e != nil {
		return nil, e
	}
	same, applied := true, true
	r := runtimeStatus{Run: run, Plan: d.ID, Config: sc.Config, Profile: spec.Profile, Version: sc.Version, Previous: sc.Current, Services: map[string]serviceStatus{}}
	for _, id := range sc.Order {
		p, e := w.probe(spec, id)
		if e != nil {
			return nil, e
		}
		j := sc.Jobs[id]
		unchanged := sameResource(p, j.Before)
		same = same && unchanged
		managed := spec.Services[id].Update != "reuse"
		switch {
		case j.Action == "off":
			applied = applied && p.State == "absent"
		case sc.Args.Stop && managed && (len(sc.Args.Only) == 0 || slices.Contains(sc.Args.Only, id)):
			applied = applied && p.State == "absent"
		case j.Action == "reuse":
			applied = applied && unchanged
		default:
			applied = applied && p.State == "healthy" && p.Revision == j.Revision
		}
		if j.Action == "off" || sc.Args.Stop && slices.Contains(sc.Args.Only, id) {
			rec := old.Services[id]
			rec.State = "stopped"
			rec.Managed = false
			rec.Resource = ""
			rec.StartedAt = ""
			rec.URL = ""
			r.Services[id] = rec
			continue
		}
		if !sc.Args.Stop && p.State != "absent" && !watchMatches(p, spec.Services[id], run) {
			applied = false
		}
		r.Services[id] = serviceStatus{StartedAt: p.StartedAt, BuildKey: j.BuildKey, Source: j.Source, Retained: j.Retained, Runtime: j.Runtime, Resource: p.Resource, Managed: managed, State: p.State, Revision: p.Revision, Target: j.Host, URL: p.URL, At: now()}
	}
	// A fixed checkout can change while all service revisions stay
	// identical (including a preview with no services). Restore a lost
	// receipt only when the entire new checkout verifies, never on a guess.
	if same && applied && !sc.Args.Stop && d.State == "switching" && old.Plan != d.ID && old.Version != sc.Version && len(run.Direct) == 0 && w.verifyInstance(run) == nil {
		same = false
	}
	if same && old.Plan != d.ID {
		if old.Version != "" {
			if e = w.verifyInstance(old.Run); e != nil {
				return nil, e
			}
		}
	} else if applied {
		if sc.Args.Stop && len(sc.Args.Only) == 0 {
			r.Version = ""
		} else if e = w.verifyInstance(run); e != nil {
			return nil, e
		}
		if old.Version == r.Version || old.Plan == d.ID {
			r.Previous = old.Previous
		}
		r.recordVerification(sc, old)
		if e = w.saveLive(r); e != nil {
			return nil, e
		}
	} else {
		return nil, errors.New("服务版本混杂或归属变化，请先由运维核实现场，禁止重跑")
	}
	if len(sc.Shared) > 0 && (d.LeaseState == "held" || d.LeaseState == "acquiring") {
		if e = w.leases(spec, sc.Shared, "release", "", d.ID); e != nil {
			return nil, e
		}
		d.LeaseState = "released"
	}
	d.State = "reconciled"
	return d, d.save(w)
}

// Bind a probe or release to the exact effective configuration used at start.
// No dynamic port allocation, source reads or checkout changes during recovery.
func (w *workspace) boundSpec(run *instanceRun, hash string) (opsSpec, error) {
	s, _, e := w.trusted(run.Target.Profile)
	if e != nil || s.Hash != hash {
		return s, errors.New("请核实原实例脚本和方案配置")
	}
	if _, e = s.inputsFor(run.Target); e != nil {
		return s, e
	}
	s.Run = &instanceRun{Target: run.Target, Ports: map[string]int{}}
	live := instances{run.Target.ID: {Version: run.Code.ID, Run: run}}
	if len(live.assignResources(&s, nil)) != 0 || !slices.Equal(run.Claims, s.Run.Claims) || fingerprint(run.Ports) != fingerprint(s.Run.Ports) {
		return s, errors.New("端口或资源超出已核实范围")
	}
	s.Run = run
	return s, nil
}
