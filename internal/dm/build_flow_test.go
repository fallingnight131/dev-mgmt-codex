package dm

import (
	"os"
	"slices"
	"testing"
)

func TestBuildManifestSwitch(t *testing.T) {
	s, w := cacheLab(t)
	s.bind("dev-1", "1")
	group := cacheEntry{ID: "units-1", Kind: "group", Task: "1", Scope: "task", Path: cacheRoot + "/versions"}
	s.cacheRegister(group)
	for _, n := range []string{"first", "next", "partial", "latest", "unused"} {
		write(t, s.file(group.Path+"/"+n+"/object"), "cache")
	}
	r := testRecipe(t)
	r.ReportGroup = "units-{task}"
	r.Command[3] = "report"
	r.Complete = true
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	run := func(input, state string, expected ...string) {
		t.Helper()
		write(t, s.file("manifest-input"), input)
		if got := runRecipe(s, 0)["build"].(Object); got["state"] != state {
			t.Fatal(got)
		}
		p, e := w.cachePlans(nil, nil)
		must(t, e)
		var want []string
		for _, n := range expected {
			want = append(want, cacheChild(group, n).ID)
		}
		slices.Sort(want)
		if !slices.Equal(p.Tiers["regular"].IDs, want) {
			t.Fatal(p)
		}
	}
	run("first", "passed")
	run("stale", "unverified")
	run("../outside", "unverified")
	run("missing", "unverified")
	run("next", "passed", "first")
	run("partial", "passed")
	run("latest", "passed", "first", "next", "partial")
	s.ok("lead", "cache clean", s.cacheRequest("regular", cacheChild(group, "first").ID))
	if !exists(s.file(group.Path+"/unused/object")) || !exists(s.file(group.Path+"/latest/object")) {
		t.Fatal("unrelated child removed")
	}
}

func TestBuildManifestErrors(t *testing.T) {
	s, w := cacheLab(t)
	a := buildAttempt{recipe: buildRecipe{ReportGroup: "other"}, task: "1", lane: "one"}
	wantError(t, a.prepareReport(w, map[string]string{}), "缓存组")
	a.report = "../../invalid"
	if a.acceptReport(w) {
		t.Fatal("escaped")
	}
	a.report = "local/nonexistent.json"
	if a.acceptReport(w) {
		t.Fatal("missing")
	}
	a.nonce = "tag"
	write(t, s.file(meta+"/"+a.report), `{"nonce":"tag","children":["child"]}`)
	if a.acceptReport(w) {
		t.Fatal("unknown group")
	}
	bad := testRecipe(t)
	bad.ReportGroup = "../unsafe"
	if bad.validate() == nil {
		t.Fatal("invalid group")
	}
	r := testRecipe(t)
	r.Command[3] = "ok"
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	attempt := buildAttempt{recipe: r, id: "daily", task: "1", dir: s.dir, source: fingerprint(r)}
	must(t, attempt.start(w))
	if d, _, _ := attempt.finish(w, nil, 1, os.ErrPermission); d.(Object)["build"].(Object)["state"] != "failed" {
		t.Fatal(d)
	}
	write(t, s.file(meta+"/operations/builds.yaml"), ":")
	if d, _, _ := attempt.finish(w, Object{}, 0, nil); d.(Object)["build"].(Object)["state"] != "unverified" {
		t.Fatal(d)
	}
	if d, n, e := attempt.finish(rejectRecord(t, w, buildFileForTask("1"), 1), nil, 1, os.ErrPermission); e == nil || n == 0 || d.(Object)["build"].(Object)["state"] != "not_saved" {
		t.Fatal("did not report storage failure")
	}
	r.Units = []string{"missing"}
	attempt.recipe = r
	if e := attempt.start(w); e == nil {
		t.Fatal("unknown unit")
	}
}

func TestBuildOpsReuse(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	setupManaged(s)
	w := s.workspace("ops")
	spec, e := w.spec("")
	must(t, e)
	svc := spec.Services["web"]
	svc.Launch = "artifact"
	svc.Recipe = "daily"
	svc.Paths = map[string][]string{"web": {"main.txt"}}
	spec.Services["web"] = svc
	must(t, w.save("services.yaml", Object{"services": spec.Services}))
	s.fail("ops", "ops inspect", nil)
	r := testRecipe(t)
	r.Repo = "other"
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	s.fail("ops", "ops inspect", nil)
	r.Repo = "web"
	r.Inputs = []string{".gitignore"}
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	get := func() (opsSpec, job) {
		t.Helper()
		current, e := w.spec("")
		must(t, e)
		if current.Services["web"].Resolved == nil || len(current.Services["web"].Paths["web"]) != 2 {
			t.Fatal("missing inputs")
		}
		s.ok("ops", "ops trust", Object{"confirm": true, "automatic": true, "hash": current.Hash})
		d := singleUnit(t, w, "start", instanceTarget("release", "1"))
		return current, d.Scope.Jobs["web"]
	}
	a, one := get()
	if one.BuildKey == "" {
		t.Fatal("no key")
	}
	write(t, s.file("scenario"), "recipe")
	var out buildOutput
	must(t, w.hook(a, hookInput{Action: "build", Service: "web", Revision: "sample"}, &out))
	must(t, w.checkOutput(out))
	a.Run = &instanceRun{Target: runTarget{ID: "release"}, Direct: map[string]string{"web": "direct"}, Directories: map[string]string{"web": "worktrees/tasks/1/web"}}
	call := func() error {
		return w.prepareOutput(a, hookInput{Action: "build", Service: "web", Revision: "direct"}, &out)
	}
	must(t, call())
	history, err := w.buildBook("1")
	must(t, err)
	if got := history.Runs[keys(history.Runs)[0]]; got.State != "passed" || got.Operation != "release/web" {
		t.Fatal(got)
	}
	a.Run.Directories["web"] = "worktrees/tasks/../web"
	if call() == nil {
		t.Fatal("invalid owner path")
	}
	a.Run.Directories["web"] = "worktrees/tasks/1/web"
	saved := a.Services["web"].Resolved
	saved.Cwd = "missing"
	if call() == nil {
		t.Fatal("missing module")
	}
	saved.Cwd = ""
	saved.Inputs = []string{"missing"}
	if call() == nil {
		t.Fatal("missing inputs")
	}
	r.Env["CARGO_BUILD_JOBS"] = "7"
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	b, two := get()
	if a.Hash == b.Hash || one.BuildKey != two.BuildKey {
		t.Fatal("scheduling changed artifact or escaped trust")
	}
	r.Env["CARGO_INCREMENTAL"] = "1"
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	_, three := get()
	if two.BuildKey == three.BuildKey {
		t.Fatal("missing build inputs")
	}
	c := cacheExample("build-1")
	s.cacheRegister(c)
	r.Cache, r.CacheKey = "build-{task}", c.Key
	svc.Resolved = &r
	_, _, e = w.opsRecipe(svc, nil, map[string]string{})
	wantError(t, e, "归属")
	dirs := map[string]string{"web": "worktrees/tasks/1/web"}
	env := map[string]string{}
	_, free, e := w.opsRecipe(svc, dirs, env)
	must(t, e)
	if env["GOCACHE"] != s.file(c.Path) {
		t.Fatal("incorrect task cache")
	}
	_, _, e = w.opsRecipe(svc, dirs, env)
	wantError(t, e, "BUSY")
	free()
	r.Cache = "build-1"
	_, _, e = w.opsRecipe(svc, nil, env)
	wantError(t, e, "归属")
	r.CacheKey = "mismatch"
	_, _, e = w.opsRecipe(svc, dirs, env)
	wantError(t, e, "兼容")
}
