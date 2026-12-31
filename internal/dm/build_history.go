package dm

import (
	"errors"
	"maps"
	"strings"
)

const buildFileLimit = 1 << 20

type buildRef struct {
	Path     string `json:"path"`
	Identity string `json:"identity"`
}
type buildRecord struct {
	Operation          string              `json:"operation,omitempty" yaml:"operation,omitempty"`
	Recipe             string              `json:"recipe"`
	Repo               string              `json:"repo,omitempty"`
	Module             string              `json:"module"`
	Purpose            string              `json:"purpose"`
	Target             string              `json:"target"`
	Variant            string              `json:"variant"`
	Toolchain          string              `json:"toolchain"`
	Inputs             string              `json:"inputs"`
	Settings           string              `json:"settings,omitempty" yaml:"settings,omitempty"`
	SuccessfulInputs   string              `json:"successful_inputs,omitempty" yaml:"successful_inputs,omitempty"`
	SuccessfulSettings string              `json:"successful_settings,omitempty" yaml:"successful_settings,omitempty"`
	State              string              `json:"state"`
	At                 string              `json:"at"`
	LastSuccess        string              `json:"last_success,omitempty" yaml:"last_success,omitempty"`
	Cost               int64               `json:"elapsed_ms,omitempty" yaml:"elapsed_ms,omitempty"`
	Current            map[string]buildRef `json:"current,omitempty" yaml:"current,omitempty"`
	Pending            map[string]buildRef `json:"pending,omitempty" yaml:"pending,omitempty"`
}
type buildUsage struct {
	Runs  map[string]buildRecord   `json:"runs"`
	Notes map[string]cacheDecision `json:"notes"`
}

func buildFileForTask(id string) string { return "local/build-usage/" + id + ".yaml" }
func (w *workspace) buildOwner(id string) error {
	if valid(id) != nil || w.cacheOwner(cacheEntry{Scope: "task", Task: id}) != nil {
		return errors.New("请核实任务编号与会话归属")
	}
	_, e := w.task(id)
	return e
}
func (w *workspace) buildBook(id string) (buildUsage, error) {
	b := buildUsage{Runs: map[string]buildRecord{}, Notes: map[string]cacheDecision{}}
	if valid(id) != nil || w.buildSettings(buildFileForTask(id), &b) != nil || b.Runs == nil || b.Notes == nil {
		return b, errors.New("构建引用记录异常，请保留现场")
	}
	return b, nil
}
func (w *workspace) saveBuildBook(id string, b buildUsage) error {
	data, e := encodeYAML(b)
	if e != nil || len(data) > buildFileLimit || safeObject(b) != nil {
		return errors.New("构建记录超出限制或包含敏感内容，请复核已停用的方案")
	}
	return w.save(buildFileForTask(id), b)
}
func (b buildUsage) referenced(c cacheEntry) bool {
	return b.claims(c, true)
}

func (b buildUsage) claims(c cacheEntry, current bool) bool {
	for _, run := range b.Runs {
		lists := []map[string]buildRef{run.Pending}
		if current {
			lists = append(lists, run.Current)
		}
		for _, m := range lists {
			for id, ref := range m {
				if id == c.ID || cacheOverlap(c.Path, ref.Path) {
					return true
				}
			}
		}
	}
	return false
}

type buildAttempt struct {
	priorPending        map[string]buildRef
	report, nonce       string
	task, id, lane, dir string
	recipe              buildRecipe
	operation           string
	inputs, source      string
	extra               bool
}

func (a *buildAttempt) start(w *workspace) error {
	r := a.recipe
	inputs, e := r.inputs(a.dir)
	if e != nil {
		return e
	}
	a.inputs = inputs
	// One current record per intent. Different platforms and feature variants
	// never replace one another. One-off filters cannot retire the full suite.
	a.lane = fingerprint([]any{a.id, r.Repo, r.Module, r.Purpose, r.Target, r.Variant, a.extra, a.operation})
	return a.record(w, "running", 0)
}

func (a *buildAttempt) record(w *workspace, state string, cost int64) error {
	if a.task == "" {
		return nil
	}
	unlock, e := w.lock("usage-" + digest([]byte(strings.ToLower(a.task))))
	if e != nil {
		return e
	}
	defer unlock()
	b, e := w.buildBook(a.task)
	if e != nil {
		return e
	}
	r := a.recipe
	refs, e := w.unitRefs(a.task, r)
	if e != nil {
		return e
	}
	run := b.Runs[a.lane]
	if state == "running" {
		a.priorPending = maps.Clone(run.Pending)
	}
	run.Operation = a.operation
	run.Recipe, run.Repo, run.Module, run.Purpose = a.id, r.Repo, r.Module, r.Purpose
	run.Target, run.Variant, run.Toolchain = r.Target, r.Variant, r.Toolchain
	run.Inputs, run.State, run.At = a.inputs, state, now()
	run.Settings = a.source
	if run.Pending == nil {
		run.Pending = map[string]buildRef{}
	}
	maps.Copy(run.Pending, refs)
	if r.ReportGroup != "" {
		// Until a fresh report exists, even a failed script may have
		// touched other children of the group.
		book, err := w.cacheBook()
		if err != nil {
			return err
		}
		if g := book[r.ReportGroup]; g.Kind == "group" && g.Task == a.task {
			run.Pending[g.ID] = buildRef{Path: g.Path}
		}
	}
	if state == "passed" {
		if r.Complete && !a.extra && a.operation == "" {
			for id, ref := range run.Current {
				if _, stillUsed := refs[id]; !stillUsed && ref.Identity != "" && b.Notes[id].State != "held" {
					b.Notes[id] = cacheDecision{State: "retired", Evidence: a.id, Identity: ref.Identity, Observed: run.LastSuccess, At: run.At, Cost: run.Cost}
				}
			}
			run.Current = refs
		} else {
			// Partial lists are positive evidence only. Never infer retirement
			// from missing writes (e.g. a hit in a compiler-managed cache).
			if run.Current == nil {
				run.Current = map[string]buildRef{}
			}
			if r.Complete && a.extra {
				// An explicitly filtered successful run may protect its own
				// live set, never every sibling in the report's parent.
				maps.Copy(run.Current, refs)
			} else {
				maps.Copy(run.Current, run.Pending)
			}
		}
		run.LastSuccess, run.Cost, run.Pending = run.At, cost, nil
		run.SuccessfulInputs, run.SuccessfulSettings = a.inputs, a.source
	}
	if state == "reused" {
		// No child ran. This invocation acquired no new data dependencies.
		run.Pending = a.priorPending
	}
	if state == "passed" {
		for id := range refs {
			if b.Notes[id].State != "held" {
				delete(b.Notes, id)
			}
		}
	}
	b.Runs[a.lane] = run
	return w.saveBuildBook(a.task, b)
}

func (a *buildAttempt) finish(w *workspace, out any, code int, err error) (any, int, error) {
	data, ok := out.(Object)
	if !ok {
		data = Object{}
	}
	state := "failed"
	if code == 0 && err == nil {
		state = "passed"
		current, e := w.recipe(a.id)
		if data["reused"] == true {
			state = "reused"
		} else if e != nil || data["evidence"] != nil && data["evidence"] != "passed" {
			state = "unverified"
		} else if after, e := a.recipe.inputs(a.dir); e != nil || after != a.inputs || fingerprint(current) != a.source {
			state = "unverified"
		} else if a.report != "" && !a.acceptReport(w) {
			state = "unverified"
		}
	}
	elapsed, _ := data["elapsed_ms"].(int64)
	if e := a.record(w, state, elapsed); e != nil {
		state = "not_saved"
		err = errors.Join(err, errors.New("构建记录未完成，请保留相关缓存并复核"))
		code = max(code, 1)
	}
	data["build"] = Object{"recipe": a.id, "state": state, "inputs": a.inputs, "temporary": a.extra}
	return data, code, err
}
