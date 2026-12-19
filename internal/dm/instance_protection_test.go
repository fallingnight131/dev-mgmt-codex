package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstanceCheckoutInterruption(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	a := instanceTarget("fixed", "1")
	a.Fixed = true
	d := singleUnit(t, w, "start", a)
	run := d.Scope.Run
	if !validRun(run) {
		t.Fatal("invalid generated record")
	}
	p := run.Directories["web"]
	sha := run.Code.Heads["web"]
	const rec = "state/operations/checkouts/fixed/web.yaml"
	run.Directories["web"] = "../other"
	if validRun(run) {
		t.Fatal("unexpected path")
	}
	wantError(t, w.verifyInstance(run), "目录")
	wantError(t, w.installInstance(run, nil), "目录")
	run.Directories["web"] = p
	run.Code.Heads["web"] = "bad"
	if validRun(run) {
		t.Fatal("bad commit")
	}
	wantError(t, w.installInstance(run, nil), "无效")
	run.Code.Heads["web"] = sha
	brokenRecord(t, w, rec, func() error { return w.installInstance(run, nil) })
	wantError(t, rejectRecord(t, w, rec, 1).installInstance(run, nil), errInterrupted.Error())
	if exists(s.file(p)) {
		t.Fatal("mutated before receipt")
	}
	wantError(t, rejectGit(t, w, 1, "worktree", "add").installInstance(run, nil), errInterrupted.Error())
	wantError(t, rejectRecord(t, w, rec, 2).installInstance(run, nil), errInterrupted.Error())
	must(t, w.installInstance(run, nil))
	must(t, w.verifyInstance(run))
	must(t, w.save(rec, checkoutReceipt{Commit: strings.Repeat("0", 40)}))
	wantError(t, w.installInstance(run, nil), "不属于")
	must(t, w.save(rec, checkoutReceipt{Commit: sha}))
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "change")
	d = singleUnit(t, w, "start", a)
	other := *run
	other.Code.Heads = map[string]string{"web": strings.Repeat("a", 40)}
	wantError(t, w.installInstance(d.Scope.Run, &other), "变化")
	g := s.file(p + "/.git")
	bytes := content(t, g)
	write(t, g, "not a worktree")
	wantError(t, w.installInstance(run, nil), "")
	write(t, g, bytes)
	must(t, w.verifyInstance(run))
	_, e := w.refresh(refreshArgs{Version: run.Code.ID})
	wantError(t, e, "saved")
	must(t, os.Rename(s.file("repos/web"), s.file("repos/moved")))
	wantError(t, w.installInstance(run, nil), "")
	wantError(t, w.retainPreview(run.Code), "")
}
func TestInstanceInvalidRecords(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	a := instanceTarget("a", "1")
	plan := opsPlanArgs{Targets: []runTarget{a}}
	sc, e := w.planInstances(plan)
	must(t, e)
	r := sc.Units[0].Run
	if !validRun(r) {
		t.Fatal(r)
	}
	r.Ports["web"] = 66000
	if validRun(r) {
		t.Fatal("port out of range")
	}
	delete(r.Ports, "web")
	before := r.Code.ID
	r.Code.ID = "bogus"
	if validRun(r) {
		t.Fatal("invalid version")
	}
	r.Code.ID = before
	stamp := r.Direct["web"]
	revise := func() { r.Code.ID = "live-" + fingerprint([]any{r.Code.Input, r.Direct})[:24] }
	r.Direct["web"] = "partial"
	revise()
	if validRun(r) {
		t.Fatal("bad digest")
	}
	r.Direct["web"] = stamp
	r.Code.Input.Tasks = append(r.Code.Input.Tasks, r.Code.Input.Tasks[0])
	revise()
	if validRun(r) {
		t.Fatal("ambiguous direct checkout")
	}
	r.Code.Input.Tasks = r.Code.Input.Tasks[:1]
	revise()
	d := w.newDeployment(sc)
	app := holdArgs{Instance: "a", Confirm: true, Reason: "review"}
	b := batch{Instance: "a", Version: r.Code}
	topic := s.task("1")
	t.Run("damaged index", func(t *testing.T) {
		corruptRecord(t, w, instancesFile)
		_, e := resolveOperations(w, plan)
		wantError(t, e, "")
		_, e = w.resolveTargets(opsPlanArgs{Choice: "bad", Targets: plan.Targets}, nil)
		wantError(t, e, "")
		_, e = w.applyInstances(&d)
		wantError(t, e, "")
		_, _, e = w.executionSpec(sc.Units[0])
		wantError(t, e, "")
		wantError(t, w.saveLive(runtimeStatus{Run: r}), "")
		_, e = holdInstance(w, app)
		wantError(t, e, "")
		wantError(t, w.checkInstanceTask("1", ""), "")
		_, e = w.nextAcceptance(acceptance{})
		wantError(t, e, "")
		_, e = w.batchVersion(&startBatch{Instance: "a"})
		wantError(t, e, "")
		_, e = w.checkBatchRuntime(&b)
		wantError(t, e, "")
		if w.latestInputs(b, topic, inputTask{}) {
			t.Fatal("trusted corrupt index")
		}
		_, e = watchPreview(w, watchArgs{Once: true})
		wantError(t, e, "")
		_, e = w.selectVersion(opsPlanArgs{}, opsSpec{}, &scope{})
		wantError(t, e, "")
	})
	t.Run("damaged queue", func(t *testing.T) {
		corruptRecord(t, w, acceptanceFile)
		_, e := w.planInstances(plan)
		wantError(t, e, "")
		_, _, e = w.executionSpec(sc.Units[0])
		wantError(t, e, "")
		_, e = nextInQueue(w, empty{})
		wantError(t, e, "")
		_, e = w.updateInstance(runtimeStatus{Run: r})
		wantError(t, e, "")
	})
	brokenRecord(t, w, endpointsFile, func() error { _, e := w.planInstances(plan); return e })
	brokenRecord(t, w, "operations/profiles/local.yaml", func() error { _, e := w.choices(); return e })
	item := "state/operations/deployments/"
	write(t, s.file(meta+"/"+item+"readme.txt"), "info")
	t.Run("damaged deployment", func(t *testing.T) {
		corruptRecord(t, w, item+"broken.yaml")
		wantError(t, w.checkInstanceTask("1", ""), "")
		_, e := w.planInstances(plan)
		wantError(t, e, "")
		_, e = w.batchVersion(&startBatch{Instance: "a"})
		wantError(t, e, "")
	})
	_, e = w.batchVersion(&startBatch{Instance: "a"})
	wantError(t, e, "固定")
	_, e = w.checkBatchRuntime(&b)
	wantError(t, e, "变动")
	if w.latestInputs(b, topic, inputTask{}) {
		t.Fatal("missing instance")
	}
	_, _, _, e = w.prepareInstance(a, true, false, instances{}, "")
	wantError(t, e, "已停止")
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{ID: "old"}}))
	_, e = w.planInstances(plan)
	wantError(t, e, "FROZEN")
}
