package dm

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

func runtimeChoice(t *testing.T, w *workspace, modes map[string]string) runtimeArgs {
	t.Helper()
	d, e := w.discover(runtimeArgs{})
	must(t, e)
	return runtimeArgs{Profile: d.Profile, Plan: d.Plan, Services: modes, Confirm: true}
}

func TestRuntimeMixedProfile(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	spec, e := w.spec("")
	must(t, e)
	worker := spec.Services["web"]
	worker.Deps = []string{"web"}
	spec.Services["worker"] = worker
	spec.Placements["worker"] = placement{Host: "server", Source: "workspace"}
	spec.Placements["web"] = placement{Host: "server", Source: "workspace"}
	must(t, w.save("services.yaml", Object{"services": spec.Services}))
	settings := profileSettings{Mode: "development", Database: "local-pg", Services: spec.Placements}
	must(t, w.save("operations/profiles/local.yaml", settings))
	target := instanceTarget("dev", "1")
	args := Object{"targets": []runTarget{target}}
	info := s.ok("ops", "ops resolve", args)
	assertField(t, info, "state", "needs_choice")
	p := s.ok("ops", "ops discover", Object{"tasks": []string{"1"}})
	assertField(t, p, "state", "needs_choice")
	if !slices.Equal(p["missing"].([]any), []any{"web", "worker"}) || p["database"] != "local-pg" || p["mode"] != "development" {
		t.Fatal(p)
	}
	modes := map[string]string{"web": "native", "worker": "docker"}
	choice := Object{"plan": p["plan"], "tasks": []string{"1"}, "services": modes, "confirm": true}
	s.fail("dev-1", "ops choose", choice)
	result := s.ok("ops", "ops choose", choice)
	if result["by"] != "ops" || exists(s.file("running-dev-web")) {
		t.Fatal("choosing changed running state")
	}
	s.refused("ops", "ops plan", args, "NEEDS_REVIEW")
	current := s.ok("ops", "ops inspect", nil)
	s.ok("ops", "ops trust", Object{"hash": current["hash"], "confirm": true, "automatic": true})
	v := s.workspace("ops")
	cfg, _, e := v.trusted("")
	must(t, e)
	if cfg.Placements["web"].Runtime != "native" || cfg.Placements["worker"].Runtime != "docker" {
		t.Fatal("selection lost")
	}
	info = s.ok("ops", "ops resolve", args)
	assertField(t, info, "state", "ready")
	profile := info["profiles"].([]any)[0].(Object)
	if profile["selected"].(Object)["worker"] != "docker" || profile["runtime_state"] != "configured" {
		t.Fatal(profile)
	}
	write(t, s.file("scenario-dev"), "record runtime")
	applyTargets(s, "start", target)
	m, e := w.instances()
	must(t, e)
	for id, mode := range modes {
		if got := content(t, s.file("runtime-dev-"+id)); got != mode+"/development/local-pg/server" || m["dev"].Services[id].Runtime != mode {
			t.Fatal(id, got)
		}
	}
	modes["worker"] = "compose"
	reselect := runtimeChoice(t, v, modes)
	_, e = chooseRuntime(v, reselect)
	wantError(t, e, "运行中")
	for _, scenario := range []string{"wrong runtime", "missing runtime"} {
		write(t, s.file("scenario-dev"), scenario)
		s.refused("ops", "ops plan", args, "RUNTIME_MISMATCH")
		if content(t, s.file("runtime-dev-worker")) != "docker/development/local-pg/server" {
			t.Fatal("unexpected fallback")
		}
	}
	write(t, s.file("scenario-dev"), "")
	applyTargets(s, "stop", runTarget{ID: "dev"})
	_, e = chooseRuntime(v, reselect)
	must(t, e)
	_, _, e = v.trusted("")
	wantError(t, e, "NEEDS_REVIEW")
	settings.Services["worker"] = placement{Host: "server", Source: "workspace", Runtime: "native"}
	must(t, v.save("operations/profiles/local.yaml", settings))
	_, e = v.spec("")
	wantError(t, e, "冲突")
	d, e := v.discover(runtimeArgs{})
	must(t, e)
	if d.State != "needs_choice" {
		t.Fatal("declaration overrode confirmed selection")
	}
}

func TestRuntimeChoiceSafety(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("lead")
	modes := map[string]string{"worker": "docker", "api": "native", "pg": "existing"}
	choice := runtimeChoice(t, w, modes)
	_, e := discoverRuntime(s.workspace("outsider"), runtimeArgs{})
	wantError(t, e, "")
	for _, bad := range []runtimeArgs{{Profile: "../invalid"}, {Profile: "missing"}, {Tasks: []string{"unknown"}}} {
		_, e := w.discover(bad)
		wantError(t, e, "")
	}
	for _, bad := range []runtimeArgs{{}, {Confirm: true, Plan: choice.Plan}, {Confirm: true, Plan: choice.Plan, Services: map[string]string{"api": "other"}}} {
		_, e = chooseRuntime(w, bad)
		wantError(t, e, "")
	}
	for _, m := range []map[string]string{{"web": "native"}, {"db": "docker"}, {"api": "existing"}} {
		wantError(t, validateRuntimes(m, map[string]placement{"db": {Source: "existing"}, "api": {Source: "workspace"}}), "归属")
	}
	write(t, s.file("repos/web/Justfile"), "worker:\n    docker run worker\n")
	_, e = chooseRuntime(w, choice)
	wantError(t, e, "PLAN_CHANGED")
	choice = runtimeChoice(t, w, modes)
	_, e = chooseRuntime(rejectRecord(t, w, runtimeFile("local"), 1), choice)
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	_, e = chooseRuntime(w, choice)
	must(t, e)
	a, e := w.discover(runtimeArgs{})
	must(t, e)
	if !maps.Equal(a.Selected.Services, modes) || a.State != "setup_required" {
		t.Fatal(a)
	}
	saved, e := chooseRuntime(w, runtimeChoice(t, w, modes))
	must(t, e)
	if saved.(runtimeSelection).At != a.Selected.At {
		t.Fatal("rewrote unchanged choices")
	}
	target := runTarget{ID: "app", Source: runSource{Kind: "baseline"}}
	s.refused("ops", "ops plan", Object{"targets": []runTarget{target}}, "SETUP_REQUIRED")
	info := s.ok("ops", "ops resolve", Object{})
	if info["state"] != "needs_choice" || !strings.Contains(info["questions"].([]any)[0].(string), "ops discover") {
		t.Fatal(info)
	}
	other := runtimeChoice(t, w, map[string]string{"api": "native"})
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{Profile: "local"}}))
	_, e = chooseRuntime(w, other)
	wantError(t, e, "验收")
	must(t, w.save(acceptanceFile, acceptance{}))
	for _, file := range []string{acceptanceFile, instancesFile, endpointsFile, "operations/profiles/local.yaml", runtimeFile("local"), "repositories.yaml"} {
		brokenRecord(t, w, file, func() error { _, e := chooseRuntime(w, other); return e })
	}
	for _, raw := range []string{"null\n", "profile: missing\n", "profile: local\nservices: {server: native}\nby: ops\nat: not-a-date\n"} {
		write(t, s.file(meta+"/"+runtimeFile("local")), raw)
		_, e = w.spec("")
		wantError(t, e, "记录不完整")
	}
	must(t, os.Remove(s.file(meta+"/"+runtimeFile("local"))))
	must(t, w.save("operations/profiles/local.yaml", profileSettings{Services: map[string]placement{"api": {Source: "workspace"}}}))
	_, e = chooseRuntime(w, runtimeChoice(t, w, map[string]string{"api": "native"}))
	must(t, e)
}

func TestRuntimeScopeAndTrust(t *testing.T) {
	s, w := instanceLab(t, "web")
	spec, e := w.spec("")
	must(t, e)
	settings := profileSettings{Services: spec.Placements, Database: "invalid/name"}
	must(t, w.save("operations/profiles/local.yaml", settings))
	_, e = w.spec("")
	wantError(t, e, "脱敏标识")
	settings.Database = "shared"
	settings.Services["worker"] = placement{Source: "workspace", Host: "server"}
	must(t, w.save("operations/profiles/local.yaml", settings))
	_, e = chooseRuntime(w, runtimeChoice(t, w, map[string]string{"web": "native"}))
	wantError(t, e, "缺少服务")
	worker := spec.Services["web"]
	spec.Services["worker"] = worker
	approveCatalog(t, w, spec, true)
	onlyWeb := runTarget{ID: "web", Source: runSource{Kind: "baseline"}, Services: []string{"web"}}
	applyTargets(s, "start", onlyWeb)
	if exists(s.file("running-web-worker")) {
		t.Fatal("started unselected service")
	}
	full := runTarget{ID: "both", Source: runSource{Kind: "baseline"}}
	s.refused("ops", "ops plan", Object{"targets": []runTarget{full}}, "RUNTIME_CHOICE_REQUIRED")
	b := settings.Services["worker"]
	b.Runtime = "unknown"
	settings.Services["worker"] = b
	must(t, w.save("operations/profiles/local.yaml", settings))
	_, e = w.spec("")
	wantError(t, e, "仅支持")
}
