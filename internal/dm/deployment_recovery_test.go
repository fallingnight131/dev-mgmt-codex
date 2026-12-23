package dm

import (
	"os"
	"slices"
	"testing"
)

func approveCatalog(t *testing.T, w *workspace, x opsSpec, automatic bool) {
	t.Helper()
	writeOpsConfig(t, w, x)
	updated, e := w.spec("")
	must(t, e)
	_, e = trustOps(w, opsArgs{Hash: updated.Hash, Confirm: true, Automatic: automatic})
	must(t, e)
}

func TestDeploymentProcessExit(t *testing.T) {
	s, w := setupDeployment(t)
	target := runTarget{ID: "release", Source: runSource{Kind: "baseline"}}
	args := Object{"targets": []runTarget{target}}
	p := s.ok("ops", "ops plan", args)
	in := Object{"id": p["id"], "confirm": true, "hosts": []string{"server"}}
	s.interrupt("ops", "ops apply", in, instancesFile, 1)
	d := loadPlan(t, w, loadPlan(t, w, p["id"].(string)).Results["release"])
	actual := content(t, s.file("version-web"))
	if content(t, s.file("lock")) != d.ID || d.State != "switching" || actual != d.Scope.Jobs["web"].Revision || exists(s.file(meta+"/"+instancesFile)) {
		t.Fatal("lost ownership or acknowledged incomplete deployment")
	}
	s.refused("ops", "ops apply", in, "已使用")
	s.fail("ops", "ops plan", args)
	if content(t, s.file("lock")) != d.ID || content(t, s.file("version-web")) != actual {
		t.Fatal("stole lease")
	}
	_, e := recoverInstances(w, instanceRecoveryArgs{ID: d.ID, Confirm: true})
	must(t, e)
	m, e := w.instances()
	must(t, e)
	if m["release"].Services["web"].Revision != actual || exists(s.file("lock")) || planned(t, w, opsPlanArgs{}).Scope.Jobs["web"].Action != "reuse" {
		t.Fatal("lost receipt recovery failed")
	}
}

func TestDeploymentCandidateRollback(t *testing.T) {
	const receipt = "state/operations/checkouts/release/web.yaml"
	for _, tt := range []struct {
		name, path string
		n          int
	}{
		{"first save", receipt, 1}, {"checkout receipt", receipt, 2}, {"publish", instancesFile, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, w := setupDeployment(t)
			old := deployBefore(t, s, w)
			d := planned(t, w, opsPlanArgs{})
			_, e := rejectRecord(t, w, tt.path, tt.n).executeDeployment(&d)
			wantError(t, e, errInterrupted.Error())
			live, e := w.instances()
			must(t, e)
			if live["release"].Version != old.Version || content(t, s.preview("web", "main.txt")) != "base\n" || exists(s.file("lock")) || content(t, s.file("version-web")) != old.Services["web"].Revision {
				t.Fatal("preview changed after aborted publication")
			}
		})
	}
}

func TestDeploymentDoesNotClobberNewInstance(t *testing.T) {
	for _, name := range []string{"owner replaced", "resource replaced"} {
		t.Run(name, func(t *testing.T) {
			s, w := setupDeployment(t)
			deployBefore(t, s, w)
			write(t, s.file("scenario"), name)
			d := planned(t, w, opsPlanArgs{})
			_, e := w.executeDeployment(&d)
			wantError(t, e, "人工核对")
			if d.Results["web"] != "manual_recovery" || content(t, s.file("version-web")) != d.Scope.Jobs["web"].Revision {
				t.Fatal("rollback overwrote third-party deployment with same revision")
			}
			must(t, os.Remove(s.file("replaced")))
		})
	}
}

func TestDependentServicesRollback(t *testing.T) {
	s, w := setupDeployment(t)
	spec, _, e := w.trusted("")
	must(t, e)
	web := spec.Services["web"]
	spec.Services["api"] = web
	web.BuildDeps = []string{"api"}
	spec.Services["web"] = web
	spec.Placements["api"] = spec.Placements["web"]
	approveCatalog(t, w, spec, false)
	old := deployBefore(t, s, w)
	write(t, s.file("rollback-order"), "")
	write(t, s.file("scenario"), "fail web")
	d := planned(t, w, opsPlanArgs{})
	if !slices.Equal(d.Scope.Prompts, []string{"server"}) || !slices.Equal(d.Scope.Order, []string{"api", "web"}) {
		t.Fatal("bad service scope")
	}
	_, e = w.executeDeployment(&d)
	wantError(t, e, "执行失败")
	if d.State != "rolled_back" || content(t, s.file("rollback-order")) != "web\napi\n" || exists(s.file("lock")) {
		t.Fatal("did not undo in reverse dependency order", d.Results)
	}
	for _, id := range []string{"web", "api"} {
		if content(t, s.file("version-"+id)) != old.Services[id].Revision || d.Results[id] != "rolled_back" {
			t.Fatal("mismatched server after rollback", id)
		}
	}
}
