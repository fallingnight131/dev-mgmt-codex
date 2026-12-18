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

func TestAutomaticDeploymentBoundaries(t *testing.T) {
	s, w := setupDeployment(t)
	must(t, w.autoUpdate())
	brokenRecord(t, w, endpointsFile, w.autoUpdate)
	live := runtimeStatus{Profile: "local", Services: map[string]serviceStatus{"web": {State: "healthy"}}}
	must(t, w.save(endpointsFile, live))
	brokenRecord(t, w, "services.yaml", w.autoUpdate)
	brokenRecord(t, w, previewFile, w.autoUpdate)
	spec, e := w.spec("")
	must(t, e)
	// Automatic consent cannot authorize a new rollout to a shared or test server.
	must(t, w.autoUpdate())
	if exists(s.file("version-web")) {
		t.Fatal("auto-deployed shared service")
	}
	spec.Hosts["server"] = environment{Kind: "test", Address: "test.invalid"}
	approveCatalog(t, w, spec, true)
	must(t, w.autoUpdate())
	if exists(s.file("version-web")) {
		t.Fatal("auto-deployed test service")
	}
	spec.Hosts["server"] = environment{Kind: "local", Address: "local.invalid"}
	web := spec.Services["web"]
	web.Deps = []string{"db"}
	spec.Services["web"] = web
	spec.Services["db"] = service{Actions: commands{"probe": web.Actions["probe"]}}
	spec.Placements["db"] = placement{Host: "server", Source: "existing"}
	write(t, s.file("version-db"), "external")
	approveCatalog(t, w, spec, false)
	must(t, w.autoUpdate())
	if exists(s.file("version-web")) {
		t.Fatal("auto-deployed without consent")
	}
	approveCatalog(t, w, spec, true)
	must(t, w.autoUpdate())
	var active runtimeStatus
	must(t, w.read(endpointsFile, &active))
	if active.Plan == "" || active.Services["db"].Managed || !active.Services["web"].Managed || content(t, s.file("version-web")) != active.Services["web"].Revision {
		t.Fatal("incorrect ownership or actual version", active)
	}
	must(t, w.autoUpdate())
	var same runtimeStatus
	must(t, w.read(endpointsFile, &same))
	if same.Plan != active.Plan {
		t.Fatal("unnecessary redeployment")
	}
	d := planned(t, w, opsPlanArgs{Stop: true})
	if !slices.Equal(d.Scope.Order, []string{"web", "db"}) {
		t.Fatal("wrong stop order")
	}
	_, e = w.executeDeployment(&d)
	must(t, e)
	if exists(s.file("version-web")) || content(t, s.file("version-db")) != "external" {
		t.Fatal("stopped external dependency or left managed service running")
	}
}

func TestDeploymentProcessExit(t *testing.T) {
	s, w := setupDeployment(t)
	d := planned(t, w, opsPlanArgs{})
	input := Object{"id": d.ID, "confirm": true, "hosts": []string{"server"}}
	// The real service action finished but the authoritative endpoint receipt
	// has not been committed. The owner and intent must survive the exit.
	s.interrupt("ops", "ops apply", input, endpointsFile, 1)
	actual := content(t, s.file("version-web"))
	observed := loadPlan(t, w, d.ID)
	if content(t, s.file("lock")) != d.ID || observed.State != "switching" || observed.Results["web"] != "applying" || actual != d.Scope.Jobs["web"].Revision || exists(s.file(meta+"/"+endpointsFile)) {
		t.Fatal("lost ownership or acknowledged incomplete deployment")
	}
	s.refused("ops", "ops apply", input, "已使用")
	changed := planned(t, w, opsPlanArgs{Restart: []string{"web"}})
	_, e := w.executeDeployment(&changed)
	wantError(t, e, "执行失败")
	if content(t, s.file("lock")) != d.ID || content(t, s.file("version-web")) != actual {
		t.Fatal("new attempt stole the lease or changed service")
	}
	// Simulate operator reconciliation using the exact persisted owner.
	spec, _, e := w.trusted("")
	must(t, e)
	must(t, w.lease(spec, "server", "release", d.ID))
	reconcile := planned(t, w, opsPlanArgs{})
	if reconcile.Scope.Jobs["web"].Action != "reuse" {
		t.Fatal("tried to redeploy after a lost receipt")
	}
	result, e := w.executeDeployment(&reconcile)
	must(t, e)
	if result.Services["web"].Managed || result.Services["web"].Revision != actual || exists(s.file("lock")) {
		t.Fatal("unverified ownership or wrong result")
	}
}

func TestDeploymentCandidateRollback(t *testing.T) {
	s, w := setupDeployment(t)
	changeCommit(t, s.file("repos/web"), "main.txt", "new version")
	_, e := w.refresh(refreshArgs{Prepare: true})
	must(t, e)
	old, e := w.preview()
	must(t, e)
	if old.Candidate == nil {
		t.Fatal("no pending version")
	}
	for _, tt := range []struct {
		name, path string
		n          int
	}{
		{"first save", previewFile, 1},
		{"transition receipt", "state/preview-transition.yaml", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := planned(t, w, opsPlanArgs{})
			_, e = rejectRecord(t, w, tt.path, tt.n).executeDeployment(&d)
			wantError(t, e, errInterrupted.Error())
			current, e := w.preview()
			must(t, e)
			if current.Current.ID != old.Current.ID || current.Candidate == nil || current.Candidate.ID != old.Candidate.ID || content(t, s.preview("web", "main.txt")) != "base\n" || exists(s.file("lock")) || exists(s.file("version-web")) {
				t.Fatal("preview changed after aborted publication")
			}
		})
	}
}

func TestDeploymentDoesNotClobberNewInstance(t *testing.T) {
	for _, name := range []string{"owner replaced", "resource replaced"} {
		t.Run(name, func(t *testing.T) {
			s, w := setupDeployment(t)
			write(t, s.file("scenario"), name)
			write(t, s.file("version-web"), "old")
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
	write(t, s.file("version-api"), "old-api")
	write(t, s.file("version-web"), "old-web")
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
		if content(t, s.file("version-"+id)) != "old-"+id || d.Results[id] != "rolled_back" {
			t.Fatal("mismatched server after rollback", id)
		}
	}
}
