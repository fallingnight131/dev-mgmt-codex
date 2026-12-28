package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstanceSharedLeaseRecovery(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	spec, e := w.spec("local")
	must(t, e)
	cmd := spec.Services["web"].Actions["probe"]
	host := environment{Kind: "shared", Address: "shared.invalid", Lease: commands{"acquire": cmd, "release": cmd, "pin": cmd, "unpin": cmd}}
	must(t, w.save("environments.yaml", Object{"environments": Object{"server": host}}))
	approveProfile(t, w, "local", true)
	a := instanceTarget("remote", "1")
	a.Watch = true
	_, e = w.planInstances(opsPlanArgs{Targets: []runTarget{a}})
	wantError(t, e, "监听")
	a.Watch = false
	p := s.ok("ops", "ops plan", Object{"targets": []runTarget{a}})
	s.fail("ops", "ops apply", Object{"id": p["id"]})
	s.fail("ops", "ops apply", Object{"id": p["id"], "confirm": true, "hosts": []string{"other"}})
	s.ok("ops", "ops apply", Object{"id": p["id"], "confirm": true, "hosts": []string{"server"}})
	live, e := w.instances()
	must(t, e)
	if len(live["remote"].Run.Direct) != 0 || exists(s.file("lock")) {
		t.Fatal("shared target not pinned to a fixed source")
	}
	s.ok("dev-1", "acceptance request", queueRequest("1", "remote"))
	b := s.ok("ops", "acceptance start", Object{"instance_id": "remote"})["active"].(Object)
	if content(t, s.file("lock")) != b["id"] {
		t.Fatal("missing pin")
	}
	s.ok("ops", "acceptance finish", Object{"batch": b["id"], "interrupt": true, "confirm": true, "reason": "停止测试", "jobs_stopped": true})
	if exists(s.file("lock")) {
		t.Fatal("leaked pin")
	}
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "changed")
	d := singleUnit(t, w, "update", runTarget{ID: "remote"})
	scenario := s.file("scenario")
	write(t, scenario, "release fails")
	_, e = w.executeDeployment(&d)
	wantError(t, e, "")
	if d.State != "failed" || d.LeaseState != "held" || content(t, s.file("lock")) != d.ID {
		t.Fatal(d.State, d.LeaseState)
	}
	x := instanceRecoveryArgs{ID: d.ID, Confirm: true}
	_, e = recoverInstances(w, x)
	wantError(t, e, "")
	must(t, os.Remove(scenario))
	_, e = recoverInstances(w, x)
	must(t, e)
	if exists(s.file("lock")) {
		t.Fatal("leaked after recovery")
	}
	d = singleUnit(t, w, "update", runTarget{ID: "remote"})
	d.State = "checking"
	must(t, d.save(w))
	x.ID = d.ID
	brokenRecord(t, w, instancesFile, func() error { _, e := recoverInstances(w, x); return e })
	tree := s.file("worktrees/integration/remote/web/main.txt")
	write(t, tree, "untracked change")
	_, e = recoverInstances(w, x)
	wantError(t, e, "PREVIEW_MODIFIED")
	write(t, tree, "changed")
	_, e = recoverInstances(w, x)
	must(t, e)
	d = singleUnit(t, w, "restart", runTarget{ID: "remote"})
	d.State = "switching"
	must(t, d.save(w))
	x.ID = d.ID
	must(t, os.Remove(s.file(meta+"/local/trust/local.yaml")))
	_, e = recoverInstances(w, x)
	wantError(t, e, "原实例")
	approveProfile(t, w, "local", true)
	_, e = recoverInstances(w, x)
	must(t, e)
	write(t, scenario, "refuse lease")
	d = singleUnit(t, w, "restart", runTarget{ID: "remote"})
	_, e = w.executeDeployment(&d)
	wantError(t, e, "拒绝")
	if d.LeaseState != "" {
		t.Fatal("release of a refused lease")
	}
	if d.State != "invalidated" {
		t.Fatal("a refused lease has no external effect", d)
	}
	must(t, w.checkInterrupted())
	_, e = recoverInstances(w, instanceRecoveryArgs{ID: d.ID, Confirm: true})
	wantError(t, e, "未找到")
}

func TestInstanceUnavailableInputs(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	a := instanceTarget("a", "1")
	b := instanceTarget("b", "1", "2")
	b.Fixed = true
	x := singleUnit(t, w, "start", b)
	check := func(t *testing.T, w *workspace, a runTarget, substr string) {
		t.Helper()
		_, err := w.planInstances(opsPlanArgs{Targets: []runTarget{a}})
		wantError(t, err, substr)
	}
	write(t, filepath.Join(s.tree("1", "web"), "changed.txt"), "new")
	check(t, rejectRecord(t, w, "state/previews/", 1), b, errInterrupted.Error())
	must(t, os.Remove(filepath.Join(s.tree("1", "web"), "changed.txt")))
	wantError(t, w.retainPreview(x.Scope.Run.Code), "已有预览引用")
	t.Run("broken change list", func(t *testing.T) { corruptRecord(t, w, "tasks/1/changes.yaml"); check(t, w, a, "") })
	t.Run("broken conflict", func(t *testing.T) { corruptRecord(t, w, "state/conflicts/case-missing.yaml"); check(t, w, a, "") })
	applyTargets(s, "start", b)
	r, e := w.instances()
	must(t, e)
	bat := batch{Instance: b.ID, Version: r[b.ID].Run.Code}
	ts := s.task("1")
	if !w.latestInputs(bat) {
		t.Fatal("current combo treated as stale")
	}
	ts.State = "paused"
	must(t, ts.save(w))
	if w.latestInputs(bat) {
		t.Fatal("unavailable task treated as current")
	}
	_, e = w.checkBatchRuntime(&batch{Instance: "b", Version: bat.Version, Profile: "other"})
	wantError(t, e, "变动")
	last := bat.Version.Input.Tasks
	bat.Version.Input.Tasks = nil
	bat.Version.Input.Bases["missing"] = target{}
	if w.latestInputs(bat) {
		t.Fatal("unknown planned repo")
	}
	delete(bat.Version.Input.Bases, "missing")
	bat.Version.Input.Bases["web"] = target{Base: "main", SHA: "stale"}
	if w.latestInputs(bat) {
		t.Fatal("stale baseline")
	}
	bat.Version.Input.Tasks = last
	must(t, os.Rename(s.file("repos/web"), s.file("repos/offline")))
	check(t, w, runTarget{ID: "base", Source: runSource{Kind: "baseline"}}, "")
}
