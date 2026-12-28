package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServingWorktreeSwitch(t *testing.T) {
	s, w, initial := intentFixture(t)
	s.create("2", "web")
	fixed := initial
	fixed.Fixed = true
	_, e := planOperations(w, opsPlanArgs{Action: "start", Targets: []runTarget{fixed}})
	wantError(t, e, "真实开发目录")
	applyTargets(s, "start", initial)
	dest := instanceTarget("stack", "2")
	root := s.tree("2", "web")
	write(t, filepath.Join(root, "ui/page.tsx"), "second")
	sw := opsPlanArgs{Action: "switch", Only: []string{"web"}, Targets: []runTarget{dest}}
	_, e = planOperations(w, opsPlanArgs{Action: "switch", Targets: []runTarget{{ID: "stack"}}})
	wantError(t, e, "新代码来源")
	delegate := sw
	delegate.Delegate = true
	delegate.Request = "delegated"
	_, e = planOperations(w, delegate)
	wantError(t, e, "由运维执行")
	write(t, filepath.Join(root, "backend/private.rs"), "new")
	if d := intentPlan(t, w, sw); d.State != "blocked" {
		t.Fatal(d)
	}
	must(t, os.Remove(filepath.Join(root, "backend/private.rs")))
	before := content(t, s.file("actual-calls"))
	d := intentPlan(t, w, sw)
	if j := d.Scope.Units[0].Jobs; j["api"].Action != "reuse" || j["web"].Action != "deploy" {
		t.Fatal(j)
	}
	applyIntent(t, w, d, "apply")
	assert := func() {
		t.Helper()
		if content(t, s.file("actual-calls")) != before+"web deploy\n" {
			t.Fatal("unexpected restarts")
		}
	}
	assert()
	a := entryArgs{"stack", "web", "2", "web"}
	_, e = serviceEntry(w, a)
	must(t, e)
	bad := a
	bad.Task = "1"
	_, e = serviceEntry(w, bad)
	wantError(t, e, "WRONG_WORKTREE")
	write(t, s.file("web-root"), "worktrees/tasks/1/web")
	_, e = serviceEntry(w, a)
	wantError(t, e, "实际目录")
	d = intentPlan(t, w, opsPlanArgs{Action: "restart", Targets: []runTarget{{ID: "stack"}}, Only: []string{"web"}})
	if d.State != "blocked" {
		t.Fatal("stale watch directory accepted")
	}
	write(t, s.file("web-root"), "worktrees/tasks/2/web")
	write(t, s.file("scenario-stack"), "wrong upstream")
	_, e = serviceEntry(w, a)
	wantError(t, e, "上游")
	_, e = serviceEntry(s.workspace("anonymous"), a)
	if e == nil {
		t.Fatal("unclear session")
	}
	_, e = serviceEntry(w, entryArgs{ID: "unknown"})
	wantError(t, e, "未登记")
	brokenRecord(t, w, instancesFile, func() error { _, e := serviceEntry(w, a); return e })
	brokenRecord(t, w, "tasks/2/task.yaml", func() error { _, e := serviceEntry(w, a); return e })
	brokenRecord(t, w, "local/trust/local.yaml", func() error { _, e := serviceEntry(w, a); return e })
	assert()
}
func TestRequestReplayAndCostGuards(t *testing.T) {
	s, w, _ := intentFixture(t)
	direct := opsPlanArgs{Action: "start", Targets: []runTarget{instanceTarget("stack", "1")}, Request: "dispatch"}
	_, e := planOperations(w, opsPlanArgs{Request: "../bad"})
	wantError(t, e, "请求编号")
	_, e = planOperations(w, opsPlanArgs{Action: "start", Delegate: true})
	wantError(t, e, "代办")
	_, e = planOperations(s.workspace("other"), opsPlanArgs{Action: "start", Targets: direct.Targets, Request: "dispatch", Delegate: true})
	if e == nil {
		t.Fatal("unbound delegate")
	}
	bad := direct
	bad.Only = []string{"api"}
	_, e = planOperations(w, bad)
	wantError(t, e, "首次运行")
	plan := intentPlan(t, w, direct)
	badRef := s.file(meta + "/" + requestFile(direct.Request))
	original := content(t, badRef)
	write(t, badRef, "id: not-found\n")
	_, e = planOperations(w, direct)
	wantError(t, e, "请求记录异常")
	_, e = applyOperations(w, applyOpsArgs{ID: plan.ID})
	wantError(t, e, "请求未登记")
	write(t, badRef, original)
	expired := plan
	expired.Expires = time.Unix(1, 0).UTC().Format(time.RFC3339Nano)
	_, e = w.prebuild(&expired)
	wantError(t, e, "有效实例计划")
	altered := plan
	altered.Key = "different"
	_, e = w.prebuild(&altered)
	wantError(t, e, "PLAN_CHANGED")
	write(t, s.file("scenario-stack"), "build fail")
	_, e = w.prebuild(&plan)
	wantError(t, e, "脚本")
	if plan.State != "invalidated" {
		t.Fatal(plan.State)
	}
	must(t, w.checkInterrupted())
	receipt, e := w.existingRequest(direct)
	must(t, e)
	if receipt.State != "invalidated" {
		t.Fatal(receipt)
	}
	if exists(s.file("running-stack-api")) {
		t.Fatal("prebuild touched runtime")
	}
}
func TestBuildScopeAndServiceIdentity(t *testing.T) {
	s, w, _ := intentFixture(t)
	path := "worktrees/tasks/1/web"
	root := s.file(path)
	run := &instanceRun{Directories: map[string]string{"web": path}, working: map[string]map[string]string{"web": {}}, Code: version{Heads: map[string]string{"web": gitTest(t, root, "rev-parse", "HEAD")}}}
	hash := func(names ...string) (string, error) { return w.scopedInputs(run, "web", names) }
	for _, name := range []string{"missing", "../unsafe", ".env"} {
		if _, e := hash(name); e == nil {
			t.Fatal(name)
		}
	}
	live := run.working["web"]
	live["backend/missing"] = "no longer there"
	_, e := hash("backend")
	wantError(t, e, "实时构建输入")
	delete(live, "backend/missing")
	dir := filepath.Join(root, "backend/app")
	write(t, dir, "test")
	must(t, os.Chmod(dir, 0700))
	live["backend/app"] = "new"
	h, e := hash("backend")
	must(t, e)
	live["backend/app"] = "deleted"
	after, e := hash("backend")
	must(t, e)
	if h == after {
		t.Fatal("stale executable")
	}
	run.Code.Heads["web"] = strings.Repeat("a", 40)
	_, e = hash("backend")
	if e == nil {
		t.Fatal("missing commit")
	}
	run.Code.Heads["web"] = ""
	_, e = hash("backend")
	wantError(t, e, "已核实")
	run.Directories["web"] = "../other"
	_, e = hash("backend")
	if e == nil {
		t.Fatal("outside")
	}
	old := serviceStatus{Resource: "123", Revision: "stable", StartedAt: "before"}
	p := probe{Resource: "123", Revision: "stable", StartedAt: "before", State: "healthy"}
	if !old.matches(p) {
		t.Fatal("same resource")
	}
	next := p
	next.StartedAt = "after"
	if old.matches(next) || sameResource(p, next) || watchMatches(p, service{Launch: "watch"}, nil) {
		t.Fatal("reused process id")
	}
	var j job
	j.Retained = true
	j.retain(serviceStatus{}, "old")
	if j.Source != "old" || j.Note == "" {
		t.Fatal(j)
	}
	svc := service{Update: "hot_reload"}
	spec := opsSpec{Order: []string{"web"}, Services: map[string]service{"web": svc}}
	oldRun := runtimeStatus{Version: "1"}
	if (opsPlanArgs{Only: []string{"web", "web"}}).validateSelection(spec, oldRun) == nil || (opsPlanArgs{Delegate: true}).validateSelection(spec, oldRun) == nil {
		t.Fatal("unapproved")
	}
	many := instances{"a": {Version: "1", Run: run}, "b": {Version: "2", Run: run}, "c": {}}
	if len((opsPlanArgs{Action: "start"}).resumeCandidate(many).Targets) != 0 {
		t.Fatal("ambiguous auto-start")
	}
}
