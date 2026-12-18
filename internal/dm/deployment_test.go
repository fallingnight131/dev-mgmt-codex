package dm

import (
	"errors"
	"os"
	"testing"
	"time"
)

func setupDeployment(t *testing.T) (sandbox, *workspace) {
	t.Helper()
	s := lab(t)
	setupRepos(s, "web")
	s.refresh()
	setupOps(s)
	return s, s.workspace("ops")
}
func planned(t *testing.T, w *workspace, req opsPlanArgs) deployment {
	t.Helper()
	d, e := planOperations(w, req)
	must(t, e)
	if plan := d.(deployment); plan.State == "planned" {
		return plan
	}
	t.Fatalf("unexpectedly blocked: %#v", d)
	return deployment{}
}
func loadPlan(t *testing.T, w *workspace, id string) deployment {
	t.Helper()
	var d deployment
	must(t, w.read("state/operations/deployments/"+id+".yaml", &d))
	return d
}
func TestDeploymentConsent(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("ops")
	_, e := applyOperations(s.workspace("stranger"), applyOpsArgs{ID: "any"})
	wantError(t, e, "")
	_, e = applyOperations(w, applyOpsArgs{ID: ".."})
	wantError(t, e, "无效 ID")
	_, e = applyOperations(w, applyOpsArgs{ID: "unlisted"})
	wantError(t, e, "unlisted")
	for _, choice := range []string{"cancel", "defer"} {
		d := w.newDeployment(scope{Order: []string{}, Jobs: map[string]job{}, Shared: []string{}, Prompts: []string{"team"}, Blocked: []string{}, Tasks: []string{}, Args: opsPlanArgs{Restart: []string{}}})
		must(t, d.save(w))
		in := applyOpsArgs{ID: d.ID, Confirm: true, Hosts: []string{"wrong"}}
		_, e = applyOperations(w, in)
		wantError(t, e, "REQUIRES_CONFIRMATION")
		in.Decision = "force"
		_, e = applyOperations(w, in)
		wantError(t, e, "无效")
		in.Decision = choice
		_, e = applyOperations(w, in)
		must(t, e)
		if loadPlan(t, w, d.ID).State != choice {
			t.Fatal("decision not recorded")
		}
		_, e = applyOperations(w, applyOpsArgs{ID: d.ID, Confirm: true, Hosts: []string{"team"}})
		wantError(t, e, "已使用")
	}
	d := w.newDeployment(scope{})
	d.Expires = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	_, e = w.executeDeployment(&d)
	wantError(t, e, "已过期")
	if d.State != "invalidated" {
		t.Fatal(d.State)
	}
	must(t, w.save(acceptanceFile, Object{"active": Object{"id": "in-use"}}))
	d = w.newDeployment(scope{})
	_, e = w.executeDeployment(&d)
	wantError(t, e, "FROZEN")
	must(t, os.Remove(s.file(meta+"/"+acceptanceFile)))
	d = w.newDeployment(scope{Args: opsPlanArgs{Profile: "missing"}})
	_, e = w.executeDeployment(&d)
	wantError(t, e, "missing")
	d = w.newDeployment(scope{})
	_, e = w.executeDeployment(&d)
	wantError(t, e, "没有服务")
	if exists(s.file("version-web")) {
		t.Fatal("unexpected deployment")
	}
}

func TestDeploymentBeforeMutation(t *testing.T) {
	s, w := setupDeployment(t)
	sc := planned(t, w, opsPlanArgs{}).Scope
	restoreConnections := content(t, s.file(meta+"/local/connections.yaml"))
	checkpoints := "state/operations/deployments/"
	for _, tt := range []struct {
		name, scenario, file, reason string
		nth                          int
	}{
		{"cannot journal", "", checkpoints, errInterrupted.Error(), 1},
		{"cannot begin build", "", checkpoints, errInterrupted.Error(), 2},
		{"builder error", "build fails", "", "执行失败", 0},
		{"invalid package", "bad checksum", "", "校验值", 0},
		{"cannot record build", "", "state/operations/builds/", errInterrupted.Error(), 1},
		{"lock refused", "refuse lease", "", "拒绝", 0},
		{"external update", "changed after lock", "", "PLAN_CHANGED", 0},
		{"trust changed", "invalidated trust", "", "部署前方案已变化", 0},
		{"artifact changed", "changed build", "", "校验值", 0},
		{"cannot begin switch", "", checkpoints, errInterrupted.Error(), 3},
		{"cannot journal action", "", checkpoints, errInterrupted.Error(), 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			write(t, s.file("scenario"), tt.scenario)
			op := w
			if tt.file != "" {
				op = rejectRecord(t, w, tt.file, tt.nth)
			}
			d := w.newDeployment(sc)
			d.Results = nil
			_, e := op.executeDeployment(&d)
			wantError(t, e, tt.reason)
			if exists(s.file("lock")) {
				t.Fatal("lease leaked")
			}
			if tt.scenario == "changed after lock" {
				if content(t, s.file("version-web")) != "somebody-else" {
					t.Fatal("overwrote newer deployment")
				}
				must(t, os.Remove(s.file("version-web")))
			}
			if tt.scenario == "invalidated trust" {
				write(t, s.file(meta+"/local/connections.yaml"), restoreConnections)
			}
			if exists(s.file("version-web")) || exists(s.file(meta+"/"+endpointsFile)) {
				t.Fatal("published failed attempt")
			}
			p := s.file(meta + "/" + buildFile("web", sc.Jobs["web"].Revision))
			if exists(p) {
				must(t, os.Remove(p))
			}
		})
	}
	must(t, w.save(endpointsFile, runtimeStatus{Profile: "other", Services: map[string]serviceStatus{"web": {State: "healthy"}}}))
	d := w.newDeployment(sc)
	_, e := w.executeDeployment(&d)
	wantError(t, e, "此前管理")
}

func TestDeploymentRollback(t *testing.T) {
	s, w := setupDeployment(t)
	server := s.file("version-web")
	for _, tt := range []struct {
		scenario, result, version string
	}{
		{"before mutation", "unchanged", "old"},
		{"fail web", "rolled_back", "old"},
		{"rollback fails", "manual_recovery", "expected"},
		{"rollback lies", "manual_recovery", "expected"},
		{"new owner", "manual_recovery", "new-owner"},
		{"wrong revision", "manual_recovery", "other-version"},
		{"unhealthy after", "manual_recovery", "expected"},
	} {
		t.Run(tt.scenario, func(t *testing.T) {
			write(t, server, "old")
			write(t, s.file("scenario"), tt.scenario)
			d := planned(t, w, opsPlanArgs{})
			_, e := w.executeDeployment(&d)
			wantError(t, e, "")
			version := tt.version
			if version == "expected" {
				version = d.Scope.Jobs["web"].Revision
			}
			if d.Results["web"] != tt.result || content(t, server) != version || exists(s.file("lock")) {
				t.Fatalf("unexpected restoration %s %v %v", content(t, server), d.Results, e)
			}
			if tt.result == "manual_recovery" {
				var live runtimeStatus
				must(t, w.read(endpointsFile, &live))
				if live.Services["web"].State != "unknown" || d.State != "failed" {
					t.Fatal("unverified rollback reported success")
				}
				must(t, os.Remove(s.file(meta+"/"+endpointsFile)))
			} else if d.State != "rolled_back" {
				t.Fatal(d.State)
			}
		})
	}
	write(t, s.file("scenario"), "")
	// A matching but unverified instance is not ours to stop. Explicitly
	// redeploy it before exercising a stop that reports misleading success.
	d := planned(t, w, opsPlanArgs{Restart: []string{"web"}})
	_, e := w.executeDeployment(&d)
	must(t, e)
	version := content(t, server)
	write(t, s.file("scenario"), "stop lies")
	d = planned(t, w, opsPlanArgs{Stop: true})
	_, e = w.executeDeployment(&d)
	wantError(t, e, "未停止")
	if d.Results["web"] != "unchanged" || content(t, server) != version {
		t.Fatal("incorrect stop receipt")
	}
}

func TestDeploymentMetadataRollback(t *testing.T) {
	s, w := setupDeployment(t)
	records := []string{"state/operations/resources.yaml", "state/operations/active-profile.yaml", endpointsFile}
	for _, name := range records {
		t.Run(name, func(t *testing.T) {
			for _, file := range records {
				write(t, s.file(meta+"/"+file), "# preserve "+file+"\nprofile: local\nversion: original\n")
			}
			write(t, s.file("version-web"), "old")
			d := planned(t, w, opsPlanArgs{})
			_, e := rejectRecord(t, w, name, 1).executeDeployment(&d)
			if !errors.Is(e, errInterrupted) || d.State != "rolled_back" || content(t, s.file("version-web")) != "old" {
				t.Fatalf("bad rollback %s %v", d.State, e)
			}
			for _, file := range records {
				if content(t, s.file(meta+"/"+file)) != "# preserve "+file+"\nprofile: local\nversion: original\n" {
					t.Errorf("stale metadata in %s", file)
				}
			}
		})
	}
}

func TestPublishRuntimePreservesLocalEdit(t *testing.T) {
	s, w := setupDeployment(t)
	resources := s.file(meta + "/state/operations/resources.yaml")
	profile := s.file(meta + "/state/operations/active-profile.yaml")
	v := *w
	v.saveRecord = func(path string, x any) error {
		if w.rel(path) == meta+"/"+endpointsFile {
			write(t, resources, "concurrent edit")
			return errInterrupted
		}
		return w.saveRecord(path, x)
	}
	d := planned(t, w, opsPlanArgs{})
	_, e := v.executeDeployment(&d)
	wantError(t, e, "记录已变化")
	if !errors.Is(e, errInterrupted) || d.State != "failed" || exists(profile) || exists(s.file("version-web")) || content(t, resources) != "concurrent edit" {
		t.Fatal("clobbered local edit or left stale state", e)
	}
	must(t, os.Mkdir(profile, 0700))
	e, undo := w.publishRuntime(runtimeStatus{Profile: "new"})
	wantError(t, e, "")
	must(t, undo)
	if content(t, resources) != "concurrent edit" {
		t.Fatal("read failure did not undo first write")
	}
}
