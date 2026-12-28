package dm

import (
	"net"
	"os"
	"testing"
)

func TestInstanceResourcePolicy(t *testing.T) {
	local := environment{Kind: "local"}
	for _, b := range []placement{
		{Source: "workspace"},
		{Port: 4000, PortEnd: 3000},
		{Source: "workspace", Resources: []resourceUse{{Kind: "bad", Key: "../", Mode: "other"}}},
	} {
		wantError(t, validatePlacement(b, local), "")
	}
	shared := resourceUse{"database", "cluster/shared", "shared", ""}
	exclusive := resourceUse{"database", "cluster/shared", "exclusive", ""}
	path := resourceUse{"path", "D:/logs", "exclusive", ""}
	if overlapUse(shared, shared) || !overlapUse(shared, exclusive) || !overlapUse(path, resourceUse{"path", "d:/LOGS/dev", "shared", ""}) || overlapUse(path, resourceUse{"path", "D:/logs2", "exclusive", ""}) {
		t.Fatal("claim matching")
	}
	auth := resourceUse{"account", "dev/test", "exclusive", "acceptance"}
	left := &instanceRun{Target: runTarget{ID: "a"}, Claims: []resourceUse{auth, shared}}
	right := &instanceRun{Target: runTarget{ID: "b"}, Claims: []resourceUse{auth, shared}}
	live := instances{"a": {Run: left, Version: "one"}}
	if len(live.issues(right, map[string]bool{"a": true}, false)) != 0 || len(live.issues(right, nil, true)) != 0 || len(live.issues(right, map[string]bool{"a": true}, true)) != 1 {
		t.Fatal("account queue")
	}
	right.Claims = []resourceUse{exclusive}
	if len(live.issues(right, nil, false)) == 0 {
		t.Fatal("shared writer")
	}
	server, e := net.Listen("tcp4", "127.0.0.1:0")
	must(t, e)
	defer server.Close()
	port := server.Addr().(*net.TCPAddr).Port
	plan := func(p int, names ...string) opsSpec {
		s := opsSpec{Run: &instanceRun{Target: runTarget{ID: "b"}, Ports: map[string]int{}}, Order: names, Placements: map[string]placement{}, Hosts: map[string]environment{"server": local}}
		for _, n := range names {
			s.Placements[n] = placement{Source: "workspace", Host: "server", Port: p}
		}
		return s
	}
	spec := plan(port, "x")
	if x := live.assignResources(&spec, nil); len(x) != 1 || x[0].Owner != "external" {
		t.Fatal(x)
	}
	spec = plan(1234, "a", "b")
	spec.Hosts["server"] = environment{Kind: "private", Address: "host"}
	if x := live.assignResources(&spec, nil); len(x) != 1 || x[0].Owner != "b" {
		t.Fatal(x)
	}
}
func TestInstanceBlockBeforeStart(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	configureInstance(t, w, []string{"web"}, []resourceUse{{"queue", "same", "exclusive", ""}}, 0)
	a, b := instanceTarget("one", "1"), instanceTarget("two", "2")
	p := s.ok("ops", "ops plan", Object{"targets": []runTarget{a, b}})
	assertField(t, p, "state", "blocked")
	s.fail("ops", "ops apply", Object{"id": p["id"], "confirm": true})
	if exists(s.file("running-one-web")) {
		t.Fatal("partial start despite conflict")
	}
	applyTargets(s, "start", a)
	assertField(t, s.ok("ops", "ops plan", Object{"targets": []runTarget{b}}), "state", "blocked")
	s.fail("ops", "ops plan", nil)
	s.ok("ops", "ops hold", Object{"instance_id": "one", "reason": "业务验收", "confirm": true})
	s.fail("ops", "ops plan", Object{"action": "restart", "targets": []runTarget{{ID: "one"}}})
	s.fail("ops", "ops hold", Object{"instance_id": "one", "reason": "another", "confirm": true})
	s.ok("ops", "ops hold", Object{"instance_id": "one", "release": true, "confirm": true})
	s.fail("ops", "ops hold", Object{"instance_id": "one", "release": true, "confirm": true})
	s.fail("ops", "ops hold", Object{"instance_id": "one"})
	s.fail("lead", "ops hold", nil)
	s.fail("ops", "ops hold", Object{"instance_id": "unknown", "confirm": true})
	for _, sc := range []string{"wrong resources", "foreign"} {
		write(t, s.file("scenario-one"), sc)
		s.fail("ops", "ops plan", Object{"targets": []runTarget{a}})
	}
	must(t, os.Remove(s.file("scenario-one")))
	write(t, s.file("running-one-web"), "other-version")
	assertField(t, s.ok("ops", "ops plan", Object{"targets": []runTarget{a}}), "state", "blocked")
}
func TestInstanceChoicesAndInvalidScope(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.ok("lead", "ops resolve", nil)
	d := s.ok("ops", "ops resolve", nil)
	s.create("2", "web")
	all := runTarget{Source: runSource{Kind: "all"}}
	s.refused("ops", "ops plan", Object{"choice": d["choice"], "targets": []runTarget{all}}, "PLAN_CHANGED")
	p := s.ok("ops", "ops resolve", Object{"targets": []runTarget{all}})
	x := p["targets"].([]any)[0].(Object)
	if len(x["source"].(Object)["items"].([]any)) != 2 {
		t.Fatal(p)
	}
	assertField(t, s.ok("ops", "ops resolve", Object{"targets": []runTarget{{}}}), "state", "needs_choice")
	assertField(t, s.ok("ops", "ops resolve", Object{"targets": []runTarget{{ID: "missing"}}}), "state", "blocked")
	must(t, w.save("operations/profiles/other.yaml", Object{"name": "shared test"}))
	assertField(t, s.ok("ops", "ops resolve", Object{"targets": []runTarget{all}}), "state", "needs_choice")
	write(t, s.file(meta+"/operations/profiles/readme.txt"), "skip")
	it := s.task("1")
	it.State = "paused"
	must(t, it.save(w))
	d = s.ok("ops", "ops resolve", nil)
	if len(d["tasks"].([]any)[0].(Object)["unavailable"].([]any)) != 1 {
		t.Fatal(d)
	}
	_, e := w.resolveTargets(opsPlanArgs{Targets: []runTarget{all}, Choice: d["choice"].(string)}, nil)
	must(t, e)
	a := instanceTarget("a", "1")
	for _, v := range []opsPlanArgs{
		{Action: "other", Targets: []runTarget{a}},
		{Targets: []runTarget{a, a}},
		{Targets: []runTarget{{Source: runSource{Kind: "all", Items: []sourceItem{{Task: "1"}}}}}},
		{Targets: []runTarget{a}, Stop: true},
	} {
		_, e = w.resolveTargets(v, nil)
		wantError(t, e, "")
	}
	live := instances{"a": {Version: "active", Run: &instanceRun{Target: a}}}
	_, e = w.resolveTargets(opsPlanArgs{Targets: []runTarget{instanceTarget("a", "2")}}, live)
	wantError(t, e, "另一套")
	must(t, w.save(instancesFile, instances{"x": {}}))
	_, e = w.instances()
	wantError(t, e, "登记异常")
	write(t, s.file(meta+"/"+instancesFile), "null")
	_, e = w.instances()
	wantError(t, e, "索引为空")
}

func TestInstanceLostPortAndOlderPlans(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	configureInstance(t, w, []string{"web"}, []resourceUse{{"queue", "safe", "exclusive", ""}}, 37452)
	a := instanceTarget("app", "1")
	obj, e := planOperations(w, opsPlanArgs{Targets: []runTarget{a}})
	must(t, e)
	old := obj.(deployment)
	old.CLI = "0.1.5"
	must(t, old.save(w))
	s.refused("ops", "ops apply", Object{"id": old.ID}, "旧版本")
	if exists(s.file("running-app-web")) {
		t.Fatal("replayed old plan")
	}
	applyTargets(s, "start", a)
	live, e := w.instances()
	must(t, e)
	_, e = w.batchVersion(&startBatch{})
	wantError(t, e, "instance_id")
	must(t, os.Remove(s.file("running-app-web")))
	port := live["app"].Run.Ports["web"]
	foreign, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	must(t, e)
	defer foreign.Close()
	assertField(t, s.ok("ops", "ops plan", Object{"targets": []runTarget{a}}), "state", "blocked")
	if exists(s.file("running-app-web")) {
		t.Fatal("took over a foreign port")
	}
}
