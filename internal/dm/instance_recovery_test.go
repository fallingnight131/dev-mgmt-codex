package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func singleUnit(t *testing.T, w *workspace, action string, target runTarget) deployment {
	t.Helper()
	sc, e := w.planInstances(opsPlanArgs{Action: action, Targets: []runTarget{target}})
	must(t, e)
	if len(sc.Units) != 1 || len(sc.Blocked) > 0 {
		t.Fatalf("plan blocked %+v", sc.Blocked)
	}
	return w.newDeployment(sc.Units[0])
}
func TestInstanceInterruptedRecovery(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	a := instanceTarget("a", "1")
	a.Fixed = true
	d := singleUnit(t, w, "start", a)
	s.fail("lead", "ops recover", nil)
	s.fail("ops", "ops recover", Object{"id": d.ID})
	must(t, d.save(w))
	s.refused("ops", "ops apply", Object{"id": d.ID}, "子计划")
	d.State = "switching"
	must(t, d.save(w))
	wantError(t, w.checkInterrupted(), "ops recover")
	wantError(t, w.checkInstanceTask("1", "web"), "待处理")
	s.fail("ops", "ops recover", Object{"id": d.ID})
	if pending := s.ok("ops", "ops recover", nil)["pending"].([]any); len(pending) != 1 {
		t.Fatal(pending)
	}
	in := instanceRecoveryArgs{ID: d.ID, Confirm: true}
	assertRecovered := func() {
		t.Helper()
		v, e := recoverInstances(w, in)
		must(t, e)
		if v.(deployment).State != "reconciled" {
			t.Fatal(v)
		}
		must(t, w.checkInterrupted())
	}
	assertRecovered() // no script ran
	d.State = "switching"
	must(t, d.save(w))
	// Simulate losing power immediately after a successful start and before
	// publishing endpoints. Never send a second start command during recovery.
	must(t, w.installInstance(d.Scope.Run, nil))
	path := s.file("running-a-web")
	write(t, path, "unrelated")
	_, e := recoverInstances(w, in)
	wantError(t, e, "混杂")
	write(t, path, d.Scope.Jobs["web"].Revision)
	write(t, s.file("scenario-a"), "foreign")
	_, e = recoverInstances(w, in)
	wantError(t, e, "归属")
	must(t, os.Remove(s.file("scenario-a")))
	_, e = recoverInstances(rejectRecord(t, w, instancesFile, 1), in)
	wantError(t, e, errInterrupted.Error())
	assertRecovered()
	live, e := w.instances()
	must(t, e)
	if live["a"].Plan != d.ID || !live["a"].Services["web"].Managed {
		t.Fatal("lost ownership")
	}
	d = singleUnit(t, w, "restart", runTarget{ID: "a"})
	d.State = "checking"
	must(t, d.save(w))
	in.ID = d.ID
	assertRecovered()
	d = singleUnit(t, w, "stop", runTarget{ID: "a"})
	in.ID = d.ID
	d.State = "switching"
	must(t, d.save(w))
	must(t, os.Remove(path))
	assertRecovered()
	live, e = w.instances()
	must(t, e)
	if live["a"].Version != "" {
		t.Fatal("interrupted stop still live")
	}
	d.Key = "wrong"
	must(t, d.save(w))
	_, e = recoverInstances(w, in)
	wantError(t, e, "不一致")
}
func TestInstanceRollbackAndPartialProgress(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	a, b := instanceTarget("a", "1"), instanceTarget("b", "2")
	a.Fixed, b.Fixed = true, true
	write(t, s.file("scenario-b"), "fail")
	p := s.ok("ops", "ops plan", Object{"targets": []runTarget{a, b}})
	s.refused("ops", "ops apply", Object{"id": p["id"]}, "rolled_back")
	live, e := w.instances()
	must(t, e)
	if len(live) != 1 || live["a"].Version == "" || exists(s.file("running-b-web")) {
		t.Fatal("failure changed another service")
	}
	old := content(t, s.file("running-a-web"))
	update := func() deployment { return singleUnit(t, w, "update", runTarget{ID: "a"}) }
	tree := s.file("worktrees/integration/a/web/main.txt")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "updated")
	d := update()
	write(t, s.file("scenario-a"), "fail")
	_, e = w.executeDeployment(&d)
	wantError(t, e, "脚本")
	if d.State != "rolled_back" || content(t, tree) != "base\n" || content(t, s.file("running-a-web")) != old {
		t.Fatal("failed to restore isolated checkout")
	}
	must(t, os.Remove(s.file("scenario-a")))
	d = update()
	_, e = rejectRecord(t, w, instancesFile, 1).executeDeployment(&d)
	wantError(t, e, errInterrupted.Error())
	if d.State != "rolled_back" || content(t, tree) != "base\n" {
		t.Fatal("publish rollback")
	}
	d = update()
	write(t, tree, "manual edit")
	_, e = w.executeDeployment(&d)
	wantError(t, e, "PREVIEW_MODIFIED")
	if content(t, tree) != "manual edit" {
		t.Fatal("overwrote user file")
	}
}
func TestInstancePlanIntegrityAndProtection(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	a := instanceTarget("a", "1")
	a.Fixed = true
	plan := func() deployment {
		p, e := planOperations(w, opsPlanArgs{Targets: []runTarget{a}})
		must(t, e)
		return p.(deployment)
	}
	d := plan()
	wantError(t, w.checkInstanceTask("1", "web"), "待处理")
	must(t, w.checkInstanceTask("1", "other"))
	pins, e := w.pins()
	must(t, e)
	if pins[d.Scope.Units[0].Version] == "" {
		t.Fatal("unpinned plan")
	}
	d.Expires = "invalid"
	_, e = w.applyInstances(&d)
	wantError(t, e, "过期")
	d = plan()
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "new")
	_, e = w.applyInstances(&d)
	wantError(t, e, "PLAN_CHANGED")
	for _, n := range []int{1, 2} {
		d = plan()
		_, e = rejectRecord(t, w, d.ID, n).applyInstances(&d)
		wantError(t, e, errInterrupted.Error())
	}
	applyTargets(s, "start", a)
	wantError(t, w.checkInstanceTask("1", ""), "运行实例")
	must(t, w.checkInstanceTask("2", ""))
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "later")
	applyTargets(s, "update", runTarget{ID: "a"})
	live, e := w.instances()
	must(t, e)
	pins, e = w.pins()
	must(t, e)
	if pins[live["a"].Version] == "" || pins[live["a"].Previous] == "" {
		t.Fatal("lost recovery pins")
	}
	if e = w.save(endpointsFile, runtimeStatus{Version: "legacy"}); e != nil {
		t.Fatal(e)
	}
	_, e = w.planInstances(opsPlanArgs{})
	wantError(t, e, "原运行")
}
