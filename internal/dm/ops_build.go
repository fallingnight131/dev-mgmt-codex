package dm

import (
	"errors"
	"fmt"
	"time"
)

func (w *workspace) buildInputs(d *deployment, spec opsSpec, v *version) (map[string]hookInput, error) {
	sc := d.Scope
	var e error
	inputs := map[string]hookInput{}
	for _, id := range sc.Order {
		j := sc.Jobs[id]
		in := hookInput{Service: id, BuildKey: j.BuildKey, Action: j.Action, Preview: v.ID, Heads: v.Heads, Revision: j.Revision, Previous: j.Before.Revision, Resource: j.Before.Resource, Lease: d.ID, Output: j.Output}
		if j.Build {
			build := in
			build.Action = "build"
			var output buildOutput
			if e = w.hook(spec, build, &output); e != nil {
				return nil, e
			}
			if e = w.checkOutput(output); e != nil {
				return nil, e
			}
			in.Output = &output
			d.Results[id] = "built"
		}
		inputs[id] = in
	}

	return inputs, nil
}
func (w *workspace) saveOutputs(sc scope, inputs map[string]hookInput) error {
	for _, id := range sc.Order {
		j := sc.Jobs[id]
		if !j.Build {
			continue
		}
		output := *inputs[id].Output
		if e := w.checkOutput(output); e != nil {
			return e
		}
		if e := w.save(buildFile(id, j.outputKey()), output); e != nil {
			return e
		}
	}
	return nil
}

// Preparation consumes the original plan. It must never install an integration
// checkout, stop a service, acquire a deployment lease or publish endpoints.
func (w *workspace) prebuild(d *deployment) (result any, err error) {
	when, e := time.Parse(time.RFC3339Nano, d.Expires)
	if e != nil || time.Now().After(when) || len(d.Scope.Units) == 0 {
		return nil, errors.New("预构建需要有效实例计划")
	}
	sc, e := w.planInstances(d.Scope.Args)
	if e != nil {
		return nil, e
	}
	if fingerprint(sc) != d.Key || len(sc.Blocked) > 0 {
		return nil, errors.New("PLAN_CHANGED 预构建范围已变化")
	}
	d.State = "preparing"
	if e = d.save(w); e != nil {
		return nil, e
	}
	defer func() {
		if err != nil {
			d.State = "invalidated"
		} else {
			d.State = "prepared"
		}
		err = errors.Join(err, d.save(w))
	}()
	for _, unit := range sc.Units {
		spec, _, e := w.executionSpec(unit)
		if e != nil || fingerprint(spec.Run) != fingerprint(unit.Run) || spec.Hash != unit.Config {
			return d, errors.New("PLAN_CHANGED 预构建输入变化")
		}
		child := w.newDeployment(unit)
		inputs, e := w.buildInputs(&child, spec, &unit.Run.Code)
		if e != nil {
			return d, e
		}
		after, _, e := w.executionSpec(unit)
		if e != nil || fingerprint(after.Run) != fingerprint(spec.Run) || after.Hash != unit.Config {
			return d, errors.New("PLAN_CHANGED 构建期间输入变化，不登记产物")
		}
		if e = w.saveOutputs(unit, inputs); e != nil {
			return d, e
		}
		for _, id := range unit.Order {
			if out := inputs[id].Output; out != nil {
				d.Results[fmt.Sprintf("%s/%s", unit.Run.Target.ID, id)] = out.SHA
			}
		}
	}
	return d, nil
}
