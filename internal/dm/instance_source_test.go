package dm

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestInstanceCrossRepoAndBaseline(t *testing.T) {
	s, w := instanceLab(t, "web", "api")
	s.create("1", "web", "api")
	s.create("2", "api")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "manual web")
	write(t, filepath.Join(s.tree("1", "api"), "extra"), "api-1")
	write(t, filepath.Join(s.tree("2", "api"), "main.txt"), "api-2")
	cross := instanceTarget("cross", "1", "2")
	cross.Source.Items[0].Repo = "web"
	applyTargets(s, "start", cross)
	if exists(s.file("worktrees/integration/cross")) || content(t, s.file("observed-cross-api")) != "api-2" || content(t, s.file("observed-cross-web")) != "manual web" {
		t.Fatal("wrong cross-repository run")
	}
	both := runTarget{ID: "both", Source: runSource{Kind: "all"}}
	applyTargets(s, "start", both)
	if !exists(s.file("worktrees/integration/both/api/extra")) || exists(s.file("worktrees/integration/both/web")) {
		t.Fatal("merged unrelated input")
	}
	m, e := w.instances()
	must(t, e)
	s.fail("ops", "ops plan", Object{"targets": []runTarget{{ID: "history", Source: runSource{Kind: "saved", Version: m["both"].Version}}}})
	head := instanceTarget("tip", "1")
	head.Source.Content = "head"
	applyTargets(s, "start", head)
	if content(t, s.file("observed-tip-web")) != "base\n" || content(t, filepath.Join(s.tree("1", "web"), "main.txt")) != "manual web" {
		t.Fatal("head mode included or discarded dirty code")
	}
	base := runTarget{ID: "base", Source: runSource{Kind: "baseline"}}
	applyTargets(s, "start", base)
	if content(t, s.file("observed-base-web")) != "base\n" {
		t.Fatal("wrong baseline")
	}
	c := instanceTarget("front", "1")
	c.Source.Items = []sourceItem{{Task: "1", Repo: "web"}, {Repo: "api", Baseline: true}}
	sc, e := w.planInstances(opsPlanArgs{Targets: []runTarget{c}})
	must(t, e)
	if sc.Units[0].Run.Direct["api"] != "" {
		t.Fatal("misread baseline")
	}
	write(t, filepath.Join(s.tree("1", "api"), "main.txt"), "incompatible")
	s.refused("ops", "ops plan", Object{"targets": []runTarget{both}}, "组合冲突")
	if content(t, s.file("worktrees/integration/both/api/main.txt")) != "api-2" {
		t.Fatal("lost working version")
	}
}
func TestInstanceInputErrors(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	need := map[string]bool{"web": true}
	bad := func(items ...sourceItem) {
		t.Helper()
		_, _, e := w.expandInputs(runSource{Kind: "worktrees", Content: "working", Items: items}, need)
		wantError(t, e, "")
	}
	a, b := sourceItem{Task: "1"}, sourceItem{Task: "2"}
	base := sourceItem{Repo: "web", Baseline: true}
	bad()
	bad(a, a)
	bad(a, base)
	bad(base, a)
	bad(sourceItem{Repo: "not-found", Task: "1"})
	bad(sourceItem{Task: "missing"})
	_, _, e := w.expandInputs(instanceTarget("test", "1").Source, map[string]bool{"web": true, "extra": true})
	wantError(t, e, "extra")
	x, y := s.task("1"), s.task("2")
	y.Depends = []string{"1"}
	must(t, y.save(w))
	bad(b)
	_, order, e := w.expandInputs(instanceTarget("ordered", "2", "1").Source, need)
	must(t, e)
	if !slices.Equal(order, []string{"1", "2"}) {
		t.Fatal(order)
	}
	x.Depends = []string{"2"}
	must(t, x.save(w))
	bad(a, b)
	x.Depends = nil
	x.Repos["web"].Parked = "released"
	must(t, x.save(w))
	bad(a)
	x.Repos["web"].Parked = ""
	x.Repos["web"].Base = "release"
	must(t, x.save(w))
	both := instanceTarget("both", "1", "2")
	_, e = w.planInstances(opsPlanArgs{Targets: []runTarget{both}})
	wantError(t, e, "基线不兼容")
	x.Repos["web"].Base = "main"
	must(t, x.save(w))
	d := dispute{ID: "case-demo", State: "pending", Report: conflictArgs{Type: "requirement", Options: []option{{Task: "1"}, {Task: "2"}}}}
	must(t, d.save(w))
	_, e = w.planInstances(opsPlanArgs{Targets: []runTarget{both}})
	wantError(t, e, "任务冲突")
	brokenRecord(t, w, "tasks/1/changes.yaml", func() error { _, _, e := w.sourceSnapshot(x, "web", "working", true); return e })
	_, _, e = w.sourceSnapshot(x, "missing", "working", true)
	wantError(t, e, "")
	_, _, e = rejectGit(t, w, 1, "ls-files", "-u").sourceSnapshot(x, "web", "working", true)
	wantError(t, e, "")
	_, _, e = rejectGit(t, w, 1, "rev-parse", "--quiet", "--verify", "--end-of-options", "HEAD^{commit}").sourceSnapshot(x, "web", "working", true)
	wantError(t, e, "HEAD")
	must(t, os.Remove(s.file(meta+"/state/conflicts/case-demo.yaml")))
	write(t, filepath.Join(s.tree("1", "web"), "change.txt"), "force merge")
	_, e = rejectGit(t, w, 1, "merge-tree").planInstances(opsPlanArgs{Targets: []runTarget{both}})
	wantError(t, e, errInterrupted.Error())
}
func TestInstanceServiceDependencies(t *testing.T) {
	spec := func() opsSpec {
		return opsSpec{
			Services: map[string]service{"web": {Deps: []string{"api"}, Build: []string{"ui"}}, "api": {BuildDeps: []string{"lib"}}, "lib": {Build: []string{"common"}}, "unused": {}},
			Order:    []string{"lib", "api", "web", "unused"}, Placements: map[string]placement{"unused": {Source: "preview"}},
		}
	}
	x := spec()
	repos, e := limitServices(&x, []string{"web"})
	must(t, e)
	if !slices.Equal(x.Order, []string{"lib", "api", "web"}) || len(repos) != 2 {
		t.Fatal(x)
	}
	for _, names := range [][]string{{"web", "web"}, {"ghost"}, nil} {
		x = spec()
		_, e = limitServices(&x, names)
		wantError(t, e, "")
	}
}
