package dm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBuildDiscoveryAndPreference(t *testing.T) {
	s := lab(t)
	setupRepos(s, "api")
	s.create("1", "api")
	w := s.workspace("lead")
	for _, name := range []string{"Cargo.toml", "package.json", "go.mod", "pyproject.toml", "mvnw", "gradlew", "CMakePresets.json", "Directory.Build.props", "server.csproj", "Makefile", "nested/index.js", "readme.txt"} {
		write(t, filepath.Join(s.tree("1", "api"), "project", name), "an untrusted command must not execute")
	}
	query := Object{"repo": "api", "task": "1", "cwd": "project", "module": "app", "purpose": "verify", "discover": true}
	out := s.ok("lead", "build inspect", query)
	if found := out["discovered"].(Object); len(found) != 9 || len(found["dotnet"].([]any)) != 2 || len(out["recipes"].(Object)) != 0 {
		t.Fatal(out)
	}
	s.ok("lead", "build inspect", Object{"repo": "api", "discover": true})
	for _, bad := range []Object{{"discover": true}, {"discover": true, "repo": "other"}, {"discover": true, "task": "1", "repo": "other"}, {"repo": "api", "discover": true, "cwd": "../api"}} {
		s.fail("lead", "build inspect", bad)
	}
	r := testRecipe(t)
	r.Default = true
	r.Repo = "api"
	other := r
	other.Default = false
	other.Variant = "debug"
	saveRecipes(t, w, map[string]buildRecipe{"fast": r, "debug": other})
	must(t, w.save("local/builds.yaml", localRecipes{Preferences: map[string][]string{"1": {"debug"}}}))
	if out = s.ok("ops", "build inspect", query); out["selected"] != "debug" || out["source"] != "task" {
		t.Fatal(out)
	}
	other.Target = "other"
	saveRecipes(t, w, map[string]buildRecipe{"fast": r, "debug": other})
	if out = s.ok("ops", "build inspect", query); out["selected"] != nil {
		t.Fatal("ambiguous platform", out)
	}
	r.Inputs = []string{""}
	if r.validate() == nil {
		t.Fatal("empty input")
	}
	write(t, s.file(meta+"/operations/builds.yaml"), strings.Repeat(" ", buildFileLimit+1))
	s.fail("lead", "build inspect", nil)
	b := buildUsage{Runs: map[string]buildRecord{"a": {Inputs: strings.Repeat("x", buildFileLimit+1)}}}
	wantError(t, w.saveBuildBook("1", b), "超出")
}

func TestBuildRetireAndScope(t *testing.T) {
	s, w := cacheLab(t)
	s.bind("dev-1", "1")
	c := cacheExample("abc")
	s.cacheRegister(c)
	c.Repo, c.Module = "api", "app"
	s.cacheRegister(c)
	other := cacheExample("unused")
	other.Module = "ui"
	s.cacheRegister(other)
	write(t, s.file(c.Path+"/one"), "object")
	write(t, s.file(other.Path+"/two"), "object")
	q := Object{"task": "1", "repo": "api", "module": "app"}
	if got := s.ok("ops", "cache inspect", q); len(got["entries"].([]any)) != 1 || got["assessment"].(Object)["abc"].(Object)["status"] != "unknown" {
		t.Fatal(got)
	}
	if got := s.ok("ops", "cache clean", q); len(got["items"].([]any)) != 1 {
		t.Fatal(got)
	}
	s.fail("ops", "cache inspect", Object{"module": "ui", "path": c.Path})
	s.fail("ops", "cache clean", Object{"module": "ui", "ids": []string{c.ID}})
	r := testRecipe(t)
	r.Units = []string{c.ID}
	r.Complete = true
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	runRecipe(s, 0)
	runRecipe(s, 0, "--", "extra")
	if got := s.ok("ops", "cache inspect", q)["assessment"].(Object)["abc"].(Object); got["status"] != "current" {
		t.Fatal(got)
	}
	book, e := w.buildBook("1")
	must(t, e)
	lanes := keys(book.Runs)
	for _, bad := range []Object{{}, {"task": "1", "lane": "absent", "evidence": "old"}} {
		s.fail("lead", "build retire", bad)
	}
	retire := func(i int, key string) {
		t.Helper()
		a := Object{"task": "1", "lane": lanes[i], "evidence": "stop-1"}
		s.fail("stranger", "build retire", a)
		p := s.ok("lead", "build retire", a)
		if !slices.Contains(p[key].([]any), any("abc")) {
			t.Fatal(p)
		}
		a["confirm"], a["plan"] = true, p["plan"]
		s.fail("lead", "build retire", a)
		a["idle"] = true
		s.ok("lead", "build retire", a)
		s.fail("lead", "build retire", a)
	}
	retire(0, "retained")
	retire(1, "review")
	if !exists(s.file(c.Path+"/one")) || len(w.cacheHint("1").([]cacheEntry)) != 1 {
		t.Fatal("retirement must preserve data and require review")
	}
	s.decideCache("abc", "held")
	if r := s.ok("lead", "cache inspect", q)["assessment"].(Object)["abc"].(Object); r["status"] != "held" {
		t.Fatal(r)
	}
	s.decideCache("abc", "retired")
	if r := s.ok("lead", "cache inspect", q)["assessment"].(Object)["abc"].(Object); r["evidence"] != "check-1" {
		t.Fatal(r)
	}
	if got := s.ok("lead", "cache clean", q)["tiers"].(Object)["regular"].(Object); len(got["ids"].([]any)) != 1 {
		t.Fatal(got)
	}
	write(t, s.file(meta+"/local/build-usage/1.yaml"), "runs: null")
	if w.cacheHint("1").(Object)["review"] != true {
		t.Fatal("corrupt usage")
	}
	s.fail("lead", "cache inspect", q)
	s.fail("lead", "build retire", Object{"task": "1", "lane": "one", "evidence": "stop-1"})
}

func TestCacheFortyTwoUnits(t *testing.T) {
	s, w := cacheLab(t)
	s.bind("dev-1", "1")
	g := cacheEntry{ID: "group", Task: "1", Scope: "task", Path: cacheRoot + "/build/variants", Kind: "group", Repo: "app", Module: "core"}
	s.cacheRegister(g)
	ids := []string{}
	for i := 0; i < 42; i++ {
		name := fmt.Sprintf("version-%02d", i)
		ids = append(ids, cacheChild(g, name).ID)
		write(t, s.file(g.Path+"/"+name+"/object"), strings.Repeat("x", 5000))
	}
	r := testRecipe(t)
	r.Complete = true
	run := func(units []string, action string, code int) {
		t.Helper()
		r.Units = units
		r.Command[3] = action
		saveRecipes(t, w, map[string]buildRecipe{"daily": r})
		runRecipe(s, code)
	}
	run(ids[:34], "ok", 0)
	s.decideCache(ids[0], "held")
	run(ids[38:], "fail", 8)
	if _, _, err := w.finishCaches(ids[38:], []string{"1"}); err == nil {
		t.Fatal("unverified build accepted at close")
	}
	if report, e := w.cachePlans(nil, nil); e != nil || len(report.Tiers["full"].IDs) != 0 {
		t.Fatal("failed build retired data", e)
	}
	run(ids[38:], "ok", 0)
	p, e := w.cachePlans(nil, nil)
	must(t, e)
	if len(p.Tiers["regular"].IDs) != 33 || len(p.Tiers["full"].IDs) != 33 {
		t.Fatal(p.Tiers)
	}
	_, _, e = w.finishCaches(ids[38:], []string{"1"})
	must(t, e)
	for _, idx := range []int{0, 34} {
		if _, _, e = w.finishCaches([]string{ids[idx]}, []string{"1"}); e == nil {
			t.Fatal("selected an unknown or held unit", idx)
		}
	}
	if hints := w.cacheHint("1", "1").([]cacheEntry); len(hints) != 37 {
		t.Fatal(len(hints))
	}
	x := s.ok("lead", "cache inspect", Object{"path": g.Path, "task": "1"})
	if x["assessment"].(Object)["group"].(Object)["status"] != "boundary" {
		t.Fatal(x)
	}
	s.decideCache(ids[35], "idle")
	write(t, s.file(g.Path+"/version-35/object"), "changed")
	if row := s.ok("ops", "cache inspect", Object{"path": g.Path})["directories"].([]any)[35].(Object); row["assessment"].(Object)["status"] != "unknown" {
		t.Fatal(row)
	}
	s.ok("lead", "cache clean", s.cacheRequest("regular", p.Tiers["regular"].IDs...))
	for i := 0; i < 42; i++ {
		if exists(s.file(fmt.Sprintf("%s/version-%02d/object", g.Path, i))) != (i == 0 || i >= 34) {
			t.Fatal(i)
		}
	}
}

func TestCacheNestedWriteCancelsRetirement(t *testing.T) {
	s, w := cacheLab(t)
	s.bind("dev-1", "1")
	a, b := cacheExample("first"), cacheExample("next")
	s.cacheRegister(a, b)
	p := s.file(a.Path + "/deep/object")
	write(t, p, "old")
	write(t, s.file(b.Path+"/object"), "new")
	r := testRecipe(t)
	r.Complete = true
	for _, id := range []string{a.ID, b.ID} {
		r.Units = []string{id}
		saveRecipes(t, w, map[string]buildRecipe{"daily": r})
		runRecipe(s, 0)
	}
	old := s.cacheRequest("regular", a.ID)
	write(t, p, "reused")
	later := time.Now().Add(time.Minute)
	must(t, os.Chtimes(p, later, later))
	s.fail("lead", "cache clean", old)
	if report, e := w.cachePlans([]string{a.ID}, nil); e != nil || report.Items[0].Status != "unknown" || !exists(p) {
		t.Fatal(report, e)
	}
	s.decideCache(a.ID, "retired")
	receipt := s.ok("lead", "cache clean", s.cacheRequest("regular", a.ID))
	if receipt["available_before"] == nil || receipt["available_after"] == nil {
		t.Fatal(receipt)
	}
}

func TestBuildProtectedUsage(t *testing.T) {
	s, w := cacheLab(t)
	c := cacheExample("x")
	write(t, s.file(c.Path+"/file"), "ok")
	group := cacheEntry{ID: "g", Path: cacheRoot + "/sample", Task: "1", Scope: "task", Kind: "group"}
	s.cacheRegister(c, group)
	r := testRecipe(t)
	r.Units = []string{c.ID}
	r.Env = nil
	saveRecipes(t, w, map[string]buildRecipe{"active": r})
	got, e := w.recipe("active")
	must(t, e)
	if _, e = got.resolve("1", &envArgs{}, map[string]string{"PATH": "untrusted"}); e == nil {
		t.Fatal("override")
	}
	attempt := buildAttempt{recipe: got, id: "active", task: "1", dir: s.dir, source: fingerprint(got)}
	must(t, attempt.start(w))
	must(t, attempt.record(w, "failed", 1))
	if x := w.cacheHint("1").([]cacheEntry); len(x) != 0 {
		t.Fatal("pending hint", x)
	}
	retire := Object{"task": "1", "lane": attempt.lane, "evidence": "issue-1"}
	review := Object{"task": "1", "ids": []string{c.ID}, "state": "held", "evidence": "issue-2"}
	reject := func() {
		t.Helper()
		s.fail("lead", "build retire", retire)
		s.fail("lead", "cache review", review)
	}
	free, e := w.lock(runLease("dev"))
	must(t, e)
	reject()
	free()
	must(t, w.save(acceptanceFile, acceptance{Queue: []queued{{Request: request{Task: "1"}}}}))
	reject()
	must(t, w.save(acceptanceFile, acceptance{}))
	bad := buildAttempt{recipe: buildRecipe{ReportGroup: group.ID}, task: "1", lane: "../../invalid"}
	if bad.prepareReport(w, map[string]string{}) == nil {
		t.Fatal("report escaped")
	}
	if w.buildSettings("../outside", new(any)) == nil {
		t.Fatal("settings escaped")
	}
	write(t, s.file(group.Path), "not a directory")
	s.fail("lead", "cache inspect", Object{"path": group.Path})
	reject()
	if _, e = w.unitRefs("1", buildRecipe{Units: []string{"unit-1"}}); e == nil {
		t.Fatal("lost group")
	}
	if w.cacheHint("1").(Object)["review"] != true {
		t.Fatal("lost group")
	}
	write(t, s.file(meta+"/"+cacheFile), "[]")
	reject()
	if _, e = w.unitRefs("1", r); e == nil {
		t.Fatal("bad index")
	}
	if attempt.record(w, "running", 0) == nil {
		t.Fatal("lost index")
	}
	write(t, s.file(meta+"/"+buildFileForTask("1")), "[]")
	if attempt.record(w, "running", 0) == nil {
		t.Fatal("lost history")
	}
}
