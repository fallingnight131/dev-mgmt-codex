package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func approveProfile(t *testing.T, w *workspace, profile string, automatic bool) opsSpec {
	t.Helper()
	s, e := w.spec(profile)
	must(t, e)
	_, e = trustOps(w, opsArgs{Profile: profile, Hash: s.Hash, Confirm: true, Automatic: automatic})
	must(t, e)
	return s
}

func TestInstanceServiceBinding(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	cfg, e := w.spec("local")
	must(t, e)
	api := cfg.Services["web"]
	web := api
	web.Deps = []string{"api"}
	api.Deps = []string{"db"}
	existing := service{Update: "reuse", Actions: commands{"probe": api.Actions["probe"]}}
	must(t, w.save("services.yaml", Object{"services": Object{"web": web, "api": api, "db": existing, "worker": cfg.Services["web"]}}))
	services := Object{
		"web":    placement{Source: "workspace", Runtime: "native", Host: "server", Port: 36651, PortEnd: 36689, Resources: []resourceUse{{"path", "data/{instance}", "exclusive", ""}}},
		"api":    placement{Source: "workspace", Runtime: "native", Host: "server", Port: 36651, PortEnd: 36689, Resources: []resourceUse{{"queue", "events/{instance}", "exclusive", ""}}},
		"db":     placement{Source: "existing", Host: "server", Connection: "db-dev", Resources: []resourceUse{{"database", "cluster/dev", "shared", ""}}},
		"worker": placement{Source: "workspace", Runtime: "native", Host: "server", Resources: []resourceUse{{"queue", "same-worker", "exclusive", ""}}},
	}
	must(t, w.save("operations/profiles/local.yaml", Object{"services": services}))
	cfg = approveProfile(t, w, "local", true)
	a, b := instanceTarget("a", "1"), instanceTarget("b", "2")
	a.Services, b.Services = []string{"web"}, []string{"web"}
	write(t, s.file("running-a-db"), "read-only")
	write(t, s.file("running-b-db"), "read-only")
	sc, e := w.planInstances(opsPlanArgs{Targets: []runTarget{a, b}})
	must(t, e)
	for _, u := range sc.Units {
		run := u.Run
		if len(u.Order) != 3 || run.Ports["api"] == run.Ports["web"] || u.Jobs["db"].Action != "reuse" {
			t.Fatal(u.Order, run.Ports)
		}
		bound, e := w.boundSpec(run, cfg.Hash)
		must(t, e)
		if bound.dependencies("web")["api"].Port != run.Ports["api"] || bound.dependencies("api")["db"].Connection != "db-dev" {
			t.Fatal("dependency routing")
		}
	}
	write(t, s.file("scenario-b"), "wrong upstream")
	s.refused("ops", "ops plan", Object{"targets": []runTarget{a, b}}, "上游")
	write(t, s.file("scenario-b"), "wrong port")
	s.refused("ops", "ops plan", Object{"targets": []runTarget{b}}, "端口")
	must(t, os.Remove(s.file("scenario-b")))
	applyTargets(s, "start", a, b)
	if exists(s.file("running-a-worker")) {
		t.Fatal("started omitted service")
	}
	write(t, s.file("scenario-b"), "wrong identity")
	s.refused("ops", "ops plan", Object{"targets": []runTarget{b}}, "交叉")
	must(t, os.Remove(s.file("scenario-b")))
	applyTargets(s, "stop", runTarget{ID: "a"})
	if !exists(s.file("running-a-db")) || exists(s.file("running-a-web")) || !exists(s.file("running-b-api")) {
		t.Fatal("external service stopped")
	}
	live, e := w.instances()
	must(t, e)
	r := live["b"]
	_, e = w.boundSpec(r.Run, "invalid")
	wantError(t, e, "原实例")
	r.Run.Ports["api"] = 1
	_, e = w.boundSpec(r.Run, r.Config)
	wantError(t, e, "超出")
	must(t, w.save(instancesFile, live))
	_, _, e = w.executionSpec(sc.Units[1])
	wantError(t, e, "PLAN_CHANGED")
	r.Run.Target.Services = []string{"missing"}
	_, e = w.boundSpec(r.Run, r.Config)
	wantError(t, e, "服务")
}

func TestInstanceStaleQueueAndWithdraw(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	a := instanceTarget("combo", "1", "2")
	a.Fixed = true
	write(t, filepath.Join(s.tree("1", "web"), "one.txt"), "change")
	applyTargets(s, "start", a)
	live, e := w.instances()
	must(t, e)
	v := live["combo"].Version
	write(t, filepath.Join(s.tree("2", "web"), "two.txt"), "queued")
	applyTargets(s, "restart", runTarget{ID: "combo"})
	if exists(s.file("worktrees/integration/combo/web/two.txt")) {
		t.Fatal("restart pulled unscheduled changes")
	}
	s.ok("dev-1", "acceptance request", queueRequest("1", "combo"))
	s.fail("unknown", "acceptance next", nil)
	s.fail("lead", "acceptance start", Object{"instance_id": "combo"})
	if state := s.ok("ops", "acceptance start", Object{"instance_id": "combo"}); state["active"] != nil {
		t.Fatal("stale dependency accepted")
	}
	a1 := withdrawArgs{ID: "req-1", Reason: "改为固定版本", Confirm: true}
	_, e = withdrawAcceptance(w, withdrawArgs{})
	wantError(t, e, "")
	_, e = withdrawAcceptance(s.workspace("dev-2"), a1)
	wantError(t, e, "")
	_, e = withdrawAcceptance(rejectRecord(t, w, "withdrawn/", 1), a1)
	wantError(t, e, errInterrupted.Error())
	s.ok("dev-1", "acceptance withdraw", Object{"id": a1.ID, "reason": a1.Reason, "confirm": true})
	_, e = withdrawAcceptance(w, a1)
	wantError(t, e, "未排队")
	assertField(t, s.ok("lead", "acceptance next", nil), "state", "empty")
	s.fail("ops", "acceptance request", queueRequest("1", "legacy"))
	req := queueRequest("1", "")
	req["version"] = v
	s.fail("ops", "acceptance request", req)
	req["instance_id"] = "combo"
	s.ok("ops", "acceptance request", req)
	write(t, s.file("scenario-combo"), "occupied")
	s.fail("ops", "acceptance start", Object{"instance_id": "combo"})
	must(t, os.Remove(s.file("scenario-combo")))
	active := s.ok("ops", "acceptance start", Object{"instance_id": "combo"})["active"].(Object)
	s.fail("ops", "ops hold", Object{"instance_id": "combo", "reason": "人工联调", "confirm": true})
	s.ok("ops", "acceptance finish", Object{"batch": active["id"], "jobs_stopped": true, "interrupt": true, "reason": "用户已离开", "confirm": true})
	applyTargets(s, "start", instanceTarget("direct", "1"), runTarget{ID: "history", Source: runSource{Kind: "saved", Version: v}})
	for _, r := range []request{{Instance: "direct"}, {Instance: "history"}, {Instance: "combo", Version: "missing"}, {Instance: "combo", Task: "3"}} {
		r.Profile = "local"
		q, e := w.nextAcceptance(acceptance{Queue: []queued{{Request: r}}})
		must(t, e)
		assertField(t, q, "state", "waiting")
	}
	q, e := w.nextAcceptance(acceptance{Queue: []queued{{}}})
	must(t, e)
	assertField(t, q, "state", "waiting")
	if w.latestInputs(batch{Instance: "history"}) {
		t.Fatal("historical request silently became latest")
	}
	bat := batch{Instance: "combo", Profile: "local", Version: live["combo"].Run.Code}
	tree := s.file("worktrees/integration/combo/web/main.txt")
	write(t, tree, "manual")
	_, e = w.checkBatchRuntime(&bat)
	wantError(t, e, "PREVIEW_MODIFIED")
	write(t, tree, "base\n")
	brokenRecord(t, w, acceptanceFile, func() error { _, e := withdrawAcceptance(w, a1); return e })
	brokenRecord(t, w, acceptanceFile, func() error { _, e := holdInstance(w, holdArgs{Instance: "direct", Confirm: true}); return e })
	must(t, os.Remove(s.file(meta+"/local/trust/local.yaml")))
	_, e = w.checkBatchRuntime(&bat)
	wantError(t, e, "原实例")
	gitTest(t, s.file("repos/web"), "update-ref", "-d", "refs/dev-mgmt/previews/"+v)
	_, e = w.checkBatchRuntime(&bat)
	wantError(t, e, "失效")
	_, e = w.savedSource(runSource{Kind: "saved", Version: v}, map[string]bool{"web": true})
	wantError(t, e, "不可用")
}
