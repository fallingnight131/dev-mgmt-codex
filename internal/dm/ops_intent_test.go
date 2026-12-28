package dm

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func intentFixture(t *testing.T) (sandbox, *workspace, runTarget) {
	t.Helper()
	s, w := instanceLab(t, "web")
	cfg, e := w.spec("local")
	must(t, e)
	web := cfg.Services["web"]
	web.Launch = "watch"
	web.Paths = map[string][]string{"web": {"ui", "contracts"}}
	api := web
	api.Launch = "artifact"
	api.Update = "build_and_restart"
	api.Paths = map[string][]string{"web": {"backend", "contracts", "Cargo.lock"}}
	api.Inputs = map[string]string{"rust": "1.90"}
	web.Deps = []string{"api"}
	cfg.Services["web"] = web
	cfg.Services["api"] = api
	cfg.Placements["web"] = placement{Host: "server", Source: "workspace", Runtime: "native", Port: 36590, PortEnd: 36600}
	cfg.Placements["api"] = placement{Host: "server", Source: "workspace", Runtime: "native", Port: 36601, PortEnd: 36610}
	approveCatalog(t, w, cfg, true)
	for _, name := range []string{"ui/page.tsx", "backend/server.rs", "contracts/args", "Cargo.lock"} {
		write(t, s.file("repos/web/"+name), "v1")
	}
	gitTest(t, s.file("repos/web"), "add", ".")
	gitTest(t, s.file("repos/web"), "commit", "-qm", "app")
	s.create("1", "web")
	return s, w, instanceTarget("stack", "1")
}
func intentPlan(t *testing.T, w *workspace, in opsPlanArgs) deployment {
	t.Helper()
	x, err := planOperations(w, in)
	must(t, err)
	return x.(deployment)
}
func applyIntent(t *testing.T, w *workspace, d deployment, decision string) {
	t.Helper()
	if d.State != "planned" {
		t.Fatal(d.Scope.Blocked)
	}
	_, e := applyOperations(w, applyOpsArgs{ID: d.ID, Confirm: true, Hosts: d.Scope.Prompts, Decision: decision})
	must(t, e)
}
func TestOperationsIntentAndArtifacts(t *testing.T) {
	s, w, target := intentFixture(t)
	first := opsPlanArgs{Action: "start", Targets: []runTarget{target}, Request: "one", Delegate: true}
	lead := s.workspace("lead")
	d := intentPlan(t, lead, first)
	if !d.Scope.Units[0].Jobs["api"].Build {
		t.Fatal("initial build missing")
	}
	result, e := planOperations(w, first)
	must(t, e)
	if result.(*deployment).ID != d.ID {
		t.Fatal("request duplicated")
	}
	_, e = applyOperations(w, applyOpsArgs{ID: d.ID})
	wantError(t, e, "其他会话")
	diff := first
	diff.Action = "restart"
	_, e = planOperations(lead, diff)
	wantError(t, e, "同一请求")
	applyIntent(t, lead, d, "prebuild")
	if content(t, s.file("actual-calls")) != "api build\n" || exists(s.file("running-stack-api")) {
		t.Fatal("prebuild started services")
	}
	first.Request = "two"
	d = intentPlan(t, lead, first)
	api := d.Scope.Units[0].Jobs["api"]
	if api.Build || api.Output == nil {
		t.Fatal("prebuild not reused")
	}
	applyIntent(t, lead, d, "apply")
	if w.runtimeOwner() != nil || lead.runtimeOwner() == nil {
		t.Fatal("delegation changed binding")
	}
	dir := s.tree("1", "web")
	entry := entryArgs{"stack", "web", "1", "web"}
	startCalls := content(t, s.file("actual-calls"))
	for _, file := range []string{"ui/page.tsx", "ui/theme.css", "ui/icon.tsx"} {
		write(t, filepath.Join(dir, file), "new text")
		info, e := serviceEntry(lead, entry)
		must(t, e)
		if info.(Object)["live"] != true || info.(Object)["page_verified"] != false || content(t, s.file("actual-calls")) != startCalls {
			t.Fatal(info)
		}
	}
	entry.Task = "2"
	_, e = serviceEntry(lead, entry)
	wantError(t, e, "WRONG_WORKTREE")
	existing := []runTarget{{ID: "stack"}}
	update := opsPlanArgs{Action: "update", Targets: existing}
	ui := intentPlan(t, w, update)
	if jobs := ui.Scope.Units[0].Jobs; jobs["api"].Action != "reuse" || jobs["web"].Action != "reload" {
		t.Fatal(jobs)
	}
	applyIntent(t, w, ui, "apply")
	if content(t, s.file("actual-calls")) != startCalls+"web reload\n" {
		t.Fatal("unnecessary build")
	}
	write(t, filepath.Join(dir, "backend/new.rs"), "another API")
	re := opsPlanArgs{Action: "restart", Targets: existing, Only: []string{"api"}}
	restart := intentPlan(t, w, re)
	if job := restart.Scope.Units[0].Jobs["api"]; job.Build || job.Revision != api.Revision || !job.Retained {
		t.Fatal(job)
	}
	applyIntent(t, w, restart, "apply")
	if !strings.HasSuffix(content(t, s.file("actual-calls")), "web reload\napi deploy\n") {
		t.Fatal("restart rebuilt")
	}
	must(t, os.Remove(s.file("running-stack-api")))
	restore := intentPlan(t, w, opsPlanArgs{Action: "start"})
	if j := restore.Scope.Units[0].Jobs; j["api"].Action != "start" || j["api"].Build || j["web"].Action != "reuse" {
		t.Fatal(j)
	}
	applyIntent(t, w, restore, "apply")
	updateD := intentPlan(t, w, update)
	if j := updateD.Scope.Units[0].Jobs; j["api"].Action != "deploy" || !j["api"].Build || j["web"].Action != "reuse" {
		t.Fatal(j)
	}
	write(t, s.file("scenario-stack"), "build fail")
	_, e = applyOperations(w, applyOpsArgs{ID: updateD.ID, Hosts: updateD.Scope.Prompts, Confirm: true})
	wantError(t, e, "脚本")
	must(t, w.checkInterrupted())
	if content(t, s.file("running-stack-api")) != api.Revision {
		t.Fatal("failed build harmed original")
	}
}
func TestBuildDriftBeforeCutover(t *testing.T) {
	s, w, target := intentFixture(t)
	applyTargets(s, "start", target)
	live, e := w.instances()
	must(t, e)
	dir := s.tree("1", "web")
	oldWeb := content(t, s.file("running-stack-web"))
	must(t, os.Remove(s.file("running-stack-api")))
	write(t, filepath.Join(dir, "backend/server.rs"), "v2")
	write(t, filepath.Join(dir, "ui/page.tsx"), "v2")
	args := opsPlanArgs{Targets: []runTarget{{ID: "stack"}}, Action: "update"}
	build := intentPlan(t, w, args)
	w.external = func(run func() error) error {
		if err := run(); err != nil {
			return err
		}
		write(t, filepath.Join(dir, "backend/server.rs"), "v3")
		return nil
	}
	_, e = applyOperations(w, applyOpsArgs{ID: build.ID, Decision: "prebuild", Hosts: build.Scope.Prompts, Confirm: true})
	wantError(t, e, "构建期间输入变化")
	job := build.Scope.Units[0].Jobs["api"]
	if exists(s.file(meta + "/" + buildFile("api", job.BuildKey))) {
		t.Fatal("published stale artifact")
	}
	w.external = nil
	plan := intentPlan(t, w, args)
	var listener net.Listener
	w.external = func(run func() error) error {
		if err := run(); err != nil {
			return err
		}
		listener, e = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", live["stack"].Run.Ports["api"]))
		must(t, e)
		t.Cleanup(func() { listener.Close() })
		return nil
	}
	_, e = applyOperations(w, applyOpsArgs{ID: plan.ID, Hosts: plan.Scope.Prompts, Confirm: true})
	wantError(t, e, "端口被占用")
	if listener == nil || content(t, s.file("running-stack-web")) != oldWeb || exists(s.file("running-stack-api")) {
		t.Fatal("other endpoint replaced")
	}
	w.external = nil
	must(t, w.checkInterrupted())
	if blocked := intentPlan(t, w, args); blocked.State != "blocked" {
		t.Fatal("ignored offline port")
	}
}

func TestCombinedAndPartialApplication(t *testing.T) {
	s, w, target := intentFixture(t)
	cfg, e := w.spec("local")
	must(t, e)
	web := cfg.Services["web"]
	web.Launch = "combined"
	cfg.Services["web"] = web
	approveCatalog(t, w, cfg, true)
	applyTargets(s, "start", target)
	write(t, filepath.Join(s.tree("1", "web"), "ui/page.tsx"), "changed live source")
	args := opsPlanArgs{Action: "restart", Targets: []runTarget{{ID: "stack"}}, Only: []string{"web"}}
	d := intentPlan(t, w, args)
	if d.State != "blocked" || !strings.Contains(d.Scope.Units[0].Jobs["web"].Note, "隐式构建") {
		t.Fatal(d.Scope.Blocked)
	}
	must(t, os.Remove(s.file("running-stack-api")))
	if x := intentPlan(t, w, args); !strings.Contains(strings.Join(x.Scope.Blocked, " "), "不健康") {
		t.Fatal(x.Scope.Blocked)
	}
}

func TestOperationServiceScope(t *testing.T) {
	s, w, target := intentFixture(t)
	applyTargets(s, "start", target)
	root := s.tree("1", "web")
	update := opsPlanArgs{Targets: []runTarget{{ID: "stack"}}, Action: "update"}
	check := func(api, web bool) {
		t.Helper()
		d := intentPlan(t, w, update)
		j := d.Scope.Units[0].Jobs
		if j["api"].Build != api || (j["web"].Action != "reuse") != web {
			t.Fatal(j)
		}
	}
	check(false, false)
	write(t, filepath.Join(root, "notes"), "irrelevant")
	check(false, false)
	write(t, filepath.Join(root, "Cargo.lock"), "changed")
	check(true, false)
	write(t, filepath.Join(root, "Cargo.lock"), "v1")
	must(t, os.Remove(filepath.Join(root, "contracts/args")))
	check(true, true)
	write(t, filepath.Join(root, "contracts/args"), "v1")
	rebuild := update
	rebuild.Action = "rebuild"
	rebuild.Only = []string{"api"}
	build := intentPlan(t, w, rebuild)
	if !build.Scope.Units[0].Jobs["api"].Build {
		t.Fatal("forced rebuild was ignored")
	}
	applyIntent(t, w, build, "apply")
	stop := update
	stop.Action = "stop"
	stop.Only = []string{"api"}
	_, e := planOperations(w, stop)
	wantError(t, e, "仍依赖")
	stop.Only = []string{"web"}
	applyIntent(t, w, intentPlan(t, w, stop), "apply")
	applyIntent(t, w, intentPlan(t, w, opsPlanArgs{Action: "restore"}), "apply")
	if exists(s.file("running-stack-web")) {
		t.Fatal("resurrected disabled service")
	}
	live, e := w.instances()
	must(t, e)
	old := live["stack"].Services["api"]
	var o buildOutput
	must(t, w.read(buildFile("api", old.BuildKey), &o))
	write(t, s.file(o.Path), "corrupt")
	re := update
	re.Action = "restart"
	re.Only = []string{"api"}
	if d := intentPlan(t, w, re); d.State != "blocked" || d.Scope.Units[0].Jobs["api"].Build {
		t.Fatal(d.Scope.Blocked)
	}
}
