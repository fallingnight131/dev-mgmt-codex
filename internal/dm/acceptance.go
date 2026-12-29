package dm

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type request struct {
	Instance     string   `json:"instance_id,omitempty" yaml:"instance_id,omitempty"`
	ID           string   `json:"id,omitempty"`
	Task         string   `json:"task"`
	Criteria     string   `json:"criteria"`
	Cases        []string `json:"cases"`
	Requirements string   `json:"requirements,omitempty"`
	Conditions   string   `json:"conditions,omitempty"`
	Version      string   `json:"version,omitempty"`
	Baselines    []string `json:"baselines,omitempty"`
	Output       bool     `json:"requires_output" yaml:"requires_output"`
	Profile      string   `json:"profile,omitempty"`
	Exclusive    bool     `json:"exclusive,omitempty"`
}
type queued struct {
	Request request `json:"request"`
	By      string  `json:"by"`
	At      string  `json:"at"`
	Reason  string  `json:"reason,omitempty"`
}
type batch struct {
	Instance string                  `json:"instance_id,omitempty" yaml:"instance_id,omitempty"`
	Phase    string                  `json:"phase,omitempty" yaml:"phase,omitempty"`
	Pinned   []string                `json:"pinned,omitempty"`
	SpecHash string                  `json:"spec_hash,omitempty" yaml:"spec_hash"`
	ID       string                  `json:"id"`
	Started  string                  `json:"started"`
	Version  version                 `json:"preview" yaml:"preview"`
	Tasks    map[string]queued       `json:"tasks"`
	Setup    string                  `json:"setup"`
	Profile  string                  `json:"profile"`
	Runtime  Object                  `json:"runtime"`
	Samples  map[string]pinnedSample `json:"samples"`
	Results  map[string]outcome      `json:"results"`
}
type acceptance struct {
	Parallel  []*batch `json:"parallel,omitempty" yaml:"parallel,omitempty"`
	Queue     []queued `json:"queue"`
	Active    *batch   `json:"active,omitempty" yaml:"active,omitempty"`
	Completed []string `json:"completed,omitempty"`
}

func (w *workspace) acceptance() (acceptance, error) {
	a := acceptance{Queue: []queued{}}
	e := optional(w.read(acceptanceFile, &a))
	if e == nil && len(a.Parallel) > 0 {
		if a.Active == nil || len(a.Parallel) >= w.Config.Acceptance.Max {
			return a, errors.New("并行验收仍在进行，请恢复对应并发设置")
		}
		seen, ids := map[string]bool{}, map[string]bool{}
		for _, b := range a.batches() {
			if b == nil || valid(b.ID) != nil || ids[b.ID] || !validInstanceID(b.Instance) || seen[b.Instance] {
				return a, errors.New("并行批次登记异常，请核实实例")
			}
			seen[b.Instance], ids[b.ID] = true, true
		}
	}
	return a, e
}
func (w *workspace) taskRole(t task, roles ...string) error {
	if w.require(roles...) == nil {
		return nil
	}
	if len(t.Repos) == 0 && w.taskSession(t.ID) == nil {
		return nil
	}
	if w.Actor != "" && w.dev(w.Actor, t.ID) == nil {
		for _, r := range t.Repos {
			if r.Owner == w.Actor {
				return nil
			}
		}
	}
	return errors.New("请由任务负责会话或获授权的管理会话操作")
}
func safeObject(x any) error {
	b, e := json.Marshal(x)
	if e != nil {
		return e
	}
	if secret.Match(b) || secret.MatchString(strings.ReplaceAll(string(b), "\\\"", "\"")) {
		return errors.New("记录中疑似含有秘密，请脱敏")
	}
	return nil
}
func requestAcceptance(w *workspace, r request) (any, error) {
	t, e := w.task(r.Task)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary", "operations"); e != nil {
		return nil, e
	}
	if slices.Contains([]string{"closed", "closing", "pending", "creating"}, t.State) || strings.TrimSpace(r.Criteria) == "" || len(r.Cases) == 0 {
		return nil, errors.New("请提供可执行任务、标准与用例")
	}
	if r.ID == "" {
		r.ID = "req-" + token()[:12]
	}
	if !validInstanceID(r.Instance) {
		return nil, errors.New("请指定有效验收实例标识 instance_id，无服务项目可使用 files_only")
	}
	m, err := w.instances()
	if err != nil {
		return nil, err
	}
	if r.Profile == "" {
		r.Profile = m[r.Instance].Profile
	}
	if r.Profile == "" {
		r.Profile = w.Config.Operations.Default
	}
	if e = valid(r.ID, r.Profile); e != nil {
		return nil, e
	}
	if e = safeObject(r); e != nil {
		return nil, e
	}
	if r.Version != "" {
		if e := valid(r.Version); e != nil {
			return nil, e
		}
		var v version
		if e = w.read("state/previews/"+r.Version+".yaml", &v); e != nil {
			return nil, e
		}
		if v.ID != r.Version || v.Input.Branch == "instance-live" {
			return nil, errors.New("请明确固定版本及对应验收实例")
		}
		if ok, err := w.retained(v); err != nil || !ok {
			return nil, errors.New("指定的验收版本已不可用")
		}
		if _, ok := v.Input.find(r.Task); !ok {
			return nil, errors.New("指定的预览未包含该任务")
		}
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	for _, item := range a.Queue {
		if item.Request.ID == r.ID {
			return nil, errors.New("请求已排队")
		}
	}
	for _, b := range a.batches() {
		for _, item := range b.Tasks {
			if item.Request.ID == r.ID {
				return nil, errors.New("请求已在验收中")
			}
		}
	}
	q := queued{Request: r, By: w.Actor, At: now()}
	a.Queue = append(a.Queue, q)
	return Object{"request": q, "position": len(a.Queue), "frozen": a.Active != nil}, w.save(acceptanceFile, a)
}

type startBatch struct {
	Instance string   `json:"instance_id,omitempty" yaml:"instance_id,omitempty"`
	Requests []string `json:"requests"`
	Profile  string   `json:"profile"`
	Setup    string   `json:"setup"`
}

func beginAcceptance(w *workspace, in startBatch) (any, error) {
	if e := w.require("operations", "primary"); e != nil {
		return nil, e
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	if a.full(w.Config.Acceptance.Max) || a.frozenIDs()[in.Instance] {
		return nil, fmt.Errorf("FROZEN %s 批次未结束", a.Active.ID)
	}
	if len(a.Queue) == 0 {
		return nil, errors.New("没有待验收任务")
	}
	instance, e := w.batchVersion(&in)
	if e != nil {
		return nil, e
	}
	if e = w.parallelCheck(a, instance); e != nil {
		return nil, e
	}
	v := &instance.Code
	if e = valid(in.Profile); e != nil {
		return nil, e
	}
	if e = safeText(in.Setup); e != nil {
		return nil, e
	}
	b := batch{Instance: in.Instance, ID: "batch-" + token()[:12], Started: now(), Tasks: map[string]queued{}, Version: *v, Setup: in.Setup, Profile: in.Profile, Results: map[string]outcome{}, Samples: map[string]pinnedSample{}}
	b.Runtime, e = w.checkBatchRuntime(&b)
	if e != nil {
		return nil, e
	}
	// A fixed combination only needs one source check per batch, even for
	// many requests. Older queued requests must be selected explicitly.
	var latest *bool
	exclusive := false
	pending := []queued{}
	for _, q := range a.Queue {
		r := q.Request
		q.Reason = ""
		_, present := v.Input.find(r.Task)
		_, duplicate := b.Tasks[r.Task]
		switch {
		case len(in.Requests) > 0 && !slices.Contains(in.Requests, r.ID):
			q.Reason = "等待后续组批"
		case duplicate || exclusive || r.Exclusive && len(b.Tasks) > 0:
			q.Reason = "按要求单独验收"
		case r.Instance != in.Instance && !(r.Instance == "" && slices.Contains(in.Requests, r.ID)):
			q.Reason = "等待指定运行实例 " + r.Instance
		case r.Profile != in.Profile:
			q.Reason = "等待运行配置 " + r.Profile
		case r.Version != "" && v.ID != r.Version:
			q.Reason = "等待预览 " + r.Version
		case !present || !runsTask(instance, r.Task):
			q.Reason = "运行组合未包含任务"
		case r.Version == "":
			if _, err := w.task(r.Task); err != nil {
				return nil, err
			}
			if latest == nil {
				current := w.latestInputs(b)
				latest = &current
			}
			if !*latest {
				q.Reason = "最新任务版本尚未生效"
			}
		}
		if q.Reason == "" {
			samples, e := w.pinSamples(r.Baselines)
			if e != nil {
				q.Reason = "基准缺失或校验失败"
			} else {
				for id, item := range samples {
					b.Samples[id] = item
				}
				b.Tasks[r.Task] = q
				exclusive = r.Exclusive
			}
		}
		if q.Reason != "" {
			pending = append(pending, q)
		}
	}
	original := a
	a.Queue = pending
	if len(b.Tasks) == 0 {
		return a, w.save(acceptanceFile, a)
	}
	prefix := "acceptance/" + b.ID + "/"
	var text strings.Builder
	for _, id := range keys(b.Tasks) {
		fmt.Fprintf(&text, "## %s\n\n%s\n\n", id, b.Tasks[id].Request.Criteria)
	}
	if e = w.write(prefix+"criteria.md", text.String()); e != nil {
		return nil, e
	}
	if e = w.save(prefix+"cases.yaml", b.Tasks); e != nil {
		return nil, e
	}
	spec, _, e := w.trusted(b.Profile)
	if e != nil {
		return nil, e
	}
	if _, e = spec.inputsFor(instance.Target); e != nil {
		return nil, e
	}
	spec.Run = instance
	b.SpecHash = spec.Hash
	for _, id := range spec.Order {
		host := spec.Placements[id].Host
		if spec.Hosts[host].Shared && spec.Services[id].Update != "reuse" && !slices.Contains(b.Pinned, host) {
			b.Pinned = append(b.Pinned, host)
		}
	}
	slices.Sort(b.Pinned)
	if e = w.save(prefix+"manifest.yaml", b); e != nil {
		return nil, e
	}
	if a.Active != nil {
		a.Parallel = append(slices.Clone(a.Parallel), a.Active)
	}
	a.Active = &b
	if len(b.Pinned) == 0 {
		return a, w.save(acceptanceFile, a)
	}
	// Persist ownership before the first external side effect. If the
	// process exits, all preview mutations stay frozen until reconciliation.
	b.Phase = "pinning"
	if e = w.save(acceptanceFile, a); e != nil {
		return nil, e
	}
	if e = w.leases(spec, b.Pinned, "pin", "unpin", b.ID); e != nil {
		if errors.Is(e, errLeaseUncertain) {
			// The target may have accepted the request before the connection
			// failed. Preserve the owner and freeze until explicit reconciliation.
			return nil, fmt.Errorf("%s: %w", b.ID, e)
		}
		return nil, errors.Join(e, w.save(acceptanceFile, original))
	}
	undo := func(cause error) error {
		if err := w.leases(spec, b.Pinned, "unpin", "", b.ID); err != nil {
			return errors.Join(cause, err)
		}
		return errors.Join(cause, w.save(acceptanceFile, original))
	}
	live, err := w.checkBatchRuntime(&b)
	if err != nil || fingerprint(live) != fingerprint(b.Runtime) {
		return nil, undo(errors.New("取得验收占用时实际版本发生变化"))
	}
	b.Phase = ""
	if e = w.save(acceptanceFile, a); e != nil {
		return nil, undo(e)
	}
	return a, nil
}

type resultArgs struct {
	LoginVerified bool     `json:"login_verified,omitempty" yaml:"login_verified,omitempty"`
	Batch         string   `json:"batch"`
	Task          string   `json:"task"`
	Outcome       string   `json:"outcome"`
	Evidence      string   `json:"evidence"`
	Artifacts     []string `json:"artifacts"`
	Comparison    string   `json:"comparison"`
}
type outcome struct {
	ID     string     `json:"id"`
	Actor  string     `json:"actor"`
	At     string     `json:"at"`
	Result resultArgs `json:"result"`
}

func (w *workspace) verifySamples(b *batch, id string) error {
	samples, e := w.pinSamples(b.Tasks[id].Request.Baselines)
	if e != nil {
		return e
	}
	for key, actual := range samples {
		if fingerprint(actual) != fingerprint(b.Samples[key]) {
			return errors.New("验收基准已变化，请重新核实")
		}
	}
	return nil
}

func resultAcceptance(w *workspace, in resultArgs) (any, error) {
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	b := a.byBatch(in.Batch)
	if b == nil {
		return nil, errors.New("验收批次不匹配")
	}
	if b.Phase != "" {
		return nil, errors.New("验收占用尚未核实或正在释放，禁止登记结果")
	}
	q, ok := b.Tasks[in.Task]
	if !ok {
		return nil, errors.New("该任务不属于本批待验任务")
	}
	t, e := w.task(in.Task)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary", "operations"); e != nil {
		return nil, e
	}
	if !slices.Contains([]string{"passed", "failed", "blocked", "interrupted"}, in.Outcome) || strings.TrimSpace(in.Evidence) == "" {
		return nil, errors.New("请提供验收结论与证据")
	}
	if e = safeObject(in); e != nil {
		return nil, e
	}
	if in.Outcome == "passed" {
		if b.Instance == "" {
			if e = w.verifyVersion(&b.Version); e != nil {
				return nil, e
			}
		} else if b.Runtime["login_required"] == true && !in.LoginVerified {
			return nil, errors.New("需要真实登录核验与脱敏证据")
		}
		runtime, err := w.checkBatchRuntime(b)
		if err != nil || fingerprint(runtime) != fingerprint(b.Runtime) {
			return nil, errors.Join(errors.New("实测运行版本或环境已变化，需复验"), err)
		}
		if q.Request.Output && len(in.Artifacts) == 0 {
			return nil, errors.New("缺少必要的成果")
		}
		if e = w.verifySamples(b, in.Task); e != nil {
			return nil, e
		}
		if len(q.Request.Baselines) > 0 && in.Comparison == "" {
			return nil, errors.New("未提供基准对比结论")
		}
	}
	for _, id := range in.Artifacts {
		if e = w.checkEvidence(id, in.Task, b.ID); e != nil {
			return nil, e
		}
	}
	o := outcome{"run-" + token()[:12], w.Actor, now(), in}
	if e = w.save("acceptance/"+b.ID+"/runs/"+o.ID+"/result.yaml", o); e != nil {
		return nil, e
	}
	if b.Results == nil {
		b.Results = map[string]outcome{}
	}
	b.Results[in.Task] = o
	return o, w.save(acceptanceFile, a)
}

type finishArgs struct {
	Batch       string `json:"batch"`
	JobsStopped bool   `json:"jobs_stopped"`
	Interrupt   bool   `json:"interrupt"`
	Reason      string `json:"reason"`
	Confirm     bool   `json:"confirm"`
}

func finishAcceptance(w *workspace, in finishArgs) (any, error) {
	if e := w.require("operations", "primary"); e != nil {
		return nil, e
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	b := a.byBatch(in.Batch)
	if b == nil || !in.JobsStopped {
		return nil, errors.New("需核实活动批次及作业已经停止")
	}
	if b.Phase == "pinning" && !in.Interrupt {
		return nil, errors.New("验收占用尚未核实，需确认中断并核对共享目标")
	}
	if in.Interrupt {
		if e = approval(in.Confirm); e != nil {
			return nil, e
		}
		if in.Reason == "" || safeText(in.Reason) != nil {
			return nil, errors.New("需注明中断原因")
		}
	}
	var note strings.Builder
	fmt.Fprintf(&note, "# %s\n\n%s\n\n", b.ID, b.Version.ID)
	for _, id := range keys(b.Tasks) {
		item, ok := b.Results[id]
		if !ok {
			if !in.Interrupt {
				return nil, fmt.Errorf("任务 %s 尚无结论", id)
			}
			item = outcome{"run-" + token()[:12], w.Actor, now(), resultArgs{Batch: b.ID, Task: id, Outcome: "interrupted", Evidence: in.Reason}}
			if e = w.save("acceptance/"+b.ID+"/runs/"+item.ID+"/result.yaml", item); e != nil {
				return nil, e
			}
			if b.Results == nil {
				b.Results = map[string]outcome{}
			}
			b.Results[id] = item
		}
		if item.Result.Outcome == "passed" {
			if e = w.verifySamples(b, id); e != nil {
				return nil, e
			}
			for _, asset := range item.Result.Artifacts {
				if e = w.checkEvidence(asset, id, b.ID); e != nil {
					return nil, e
				}
			}
		}
		fmt.Fprintf(&note, "## %s · %s\n\n%s\n\n%s\n\n", id, item.Result.Outcome, item.Result.Evidence, item.ID)
	}
	if e = w.write("acceptance/"+b.ID+"/result.md", note.String()); e != nil {
		return nil, e
	}
	if e = w.save("acceptance/"+b.ID+"/outcomes.yaml", b.Results); e != nil {
		return nil, e
	}
	if len(b.Pinned) > 0 {
		spec, _, e := w.trusted(b.Profile)
		if e != nil {
			return nil, e
		}
		if b.Instance != "" {
			entries, readErr := w.instances()
			if readErr != nil || entries[b.Instance].Version != b.Version.ID {
				return nil, errors.New("请核实原验收实例及共享占用")
			}
			spec.Run = entries[b.Instance].Run
		}
		if spec.Hash != b.SpecHash {
			return nil, errors.New("共享环境绑定已经变化，先核对和恢复原绑定")
		}
		// A retry after a lost release receipt must preserve the exact
		// recorded outcomes and unpin with the original batch ID.
		if b.Phase != "releasing" {
			b.Phase = "releasing"
			if e = w.save(acceptanceFile, a); e != nil {
				return nil, e
			}
		}
		if e = w.leases(spec, b.Pinned, "unpin", "", b.ID); e != nil {
			return nil, e
		}
	}
	a.Completed = append(a.Completed, b.ID)
	a.removeBatch(b.ID)
	if e = w.save(acceptanceFile, a); e != nil {
		return nil, e
	}
	result := Object{"released": b.ID, "results": b.Results, "queued": len(a.Queue)}
	if b.Instance != "" {
		if next, err := w.nextAcceptance(a); err == nil {
			result["queue"] = next
		}
	}
	return result, nil
}
