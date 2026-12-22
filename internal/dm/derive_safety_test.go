package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeriveCarryFaults(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	w := s.workspace("lead")
	a := s.tree("1", "web")
	head := changeCommit(t, a, "a", "keep")
	s.publish("1")
	stage := gitTest(t, a, "write-tree")
	write(t, filepath.Join(a, "a"), "changed")
	write(t, filepath.Join(a, "unselected"), sampleAssignment+"example_test_only_12345678")
	parent := s.task("1")
	selected := []string{"a"}
	if _, err := w.carryPatch(parent, "other", head, selected); err == nil {
		t.Fatal("missing repository")
	}
	if _, err := w.carryPatch(parent, "web", "wrong", selected); err == nil {
		t.Fatal("wrong head")
	}
	for _, args := range [][]string{{"ls-files", "-u"}, {"diff", "--no-ext-diff"}, {"read-tree", head}, {"add", "-A"}, {"diff", "--binary"}} {
		_, err := rejectGit(t, w, 1, args...).carryPatch(parent, "web", head, selected)
		if err == nil {
			t.Fatal(args)
		}
	}
	_, err := rejectGit(t, w, 2, "diff", "--no-ext-diff").carryPatch(parent, "web", head, selected)
	wantError(t, err, "SNAPSHOT_CHANGED")
	s.fail("lead", "task plan", deriveInput("1", "2", "working", "unselected"))
	s.fail("lead", "task plan", deriveInput("1", "2", "baseline", "a"))
	s.fail("lead", "task plan", Object{"title": "no source", "repositories": Object{"web": Object{"branch": "perf/2", "from_version": "commit"}}})
	s.fail("lead", "task plan", Object{"title": "mixed targets", "from_task": "1", "repositories": Object{"web": Object{"branch": "perf/2", "target": "feat/1"}}})
	b := s.derive("1", "2", "working", "a")
	tree := s.tree("2", "web")
	if exists(filepath.Join(tree, "unselected")) || content(t, filepath.Join(tree, "a")) != "changed" || gitTest(t, a, "write-tree") != stage {
		t.Fatal("unsafe carry")
	}
	if e := w.applyCarry(b, "web", rejectGit(t, w, 1, "status").git(tree)); e == nil {
		t.Fatal("unreadable target")
	}
	bad := b
	bad.Parent = "missing"
	if e := w.applyCarry(bad, "web", at(tree)); e == nil {
		t.Fatal("missing source")
	}
	s.ok("lead", "git fetch", Object{"repo": "web", "base": "origin/feat/1", "confirm": true})
	gitTest(t, repo, "remote", "set-url", "origin", s.file("different.git"))
	s.fail("lead", "task plan", deriveInput("1", "3", "remote"))
	s.fail("lead", "task plan", deriveInput("1", "3", "local", "a"))
}

func TestDeriveLookupReadFailures(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	w := s.workspace("lead")
	q := sourceQuery{ID: "1"}
	if _, err := taskSources(s.workspace("unknown"), q); err == nil {
		t.Fatal("unbound")
	}
	for _, name := range []string{"tasks/1/task.yaml", "repositories.yaml"} {
		brokenRecord(t, w, name, func() error { _, e := taskSources(w, q); return e })
	}
	for _, args := range [][]string{{"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/feat/1^{commit}"}, {"rev-parse", "--path-format=absolute", "--git-common-dir"}, {"status"}} {
		if _, err := taskSources(rejectGit(t, w, 1, args...), q); err == nil {
			t.Fatal(args)
		}
	}
	e := w.deriveRepo(task{Parent: "missing"}, "web", repoRequest{}, &preparedRepo{}, at(repo))
	if e == nil {
		t.Fatal("missing parent")
	}
	// A parked task retains its exact local commit. Moving a branch name
	// outside the plugin cannot silently change that starting point.
	head := changeCommit(t, s.tree("1", "web"), "selection", "v1")
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("1", "park", false)))
	gitTest(t, repo, "update-ref", "refs/heads/feat/1", "main", head)
	s.refused("lead", "task plan", deriveInput("1", "3", "local"), "暂停")
}

func TestDerivedDependencyEvidenceFailures(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	w := s.workspace("lead")
	parent := changeCommit(t, s.tree("1", "web"), "selection", "one")
	s.publish("1")
	s.derive("1", "2", "pushed")
	b := s.tree("2", "web")
	child := changeCommit(t, b, "speed", "fast")
	g := at(b)
	req := dependencyArgs{ID: "2", Repo: "web", Action: "inherit", Evidence: "checked"}
	s.fail("lead", "task dependency", Object{"id": "missing"})
	s.fail("ops", "task dependency", Object{"id": "2", "repo": "web"})
	s.fail("lead", "task dependency", Object{"id": "2", "repo": "missing"})
	s.refused("lead", "task dependency", Object{"id": "2", "repo": "web", "action": "unsupported", "evidence": "reviewed"}, "未知依赖")
	s.create("3", "web")
	for _, name := range []string{"tasks/1/task.yaml", "tasks/3/task.yaml"} {
		brokenRecord(t, w, name, func() error { _, e := taskDependency(w, req); return e })
	}
	for _, args := range [][]string{{"rev-parse", "--quiet", "--verify", "--end-of-options", "HEAD^{commit}"}, {"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/feat/1^{commit}"}, {"merge-base", "--is-ancestor", parent, child}, {"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/main^{commit}"}, {"merge-base", "--is-ancestor", parent, gitTest(t, repo, "rev-parse", "main")}} {
		if _, err := taskDependency(rejectGit(t, w, 1, args...), req); err == nil {
			t.Fatal(args)
		}
	}
	tr := s.task("2").Repos["web"]
	if _, e := w.landed("web", tr, g, ""); e == nil {
		t.Fatal("invalid base")
	}
	if _, e := w.formalBase("not-found", tr, g); e == nil {
		t.Fatal("missing repository")
	}
	if _, e := w.sourceHead(task{}, "web", g); e == nil {
		t.Fatal("absent parent")
	}
	if _, e := w.sourceHead(task{ID: "missing", Repos: map[string]*taskRepo{"web": {Retired: true}}}, "web", g); e == nil {
		t.Fatal("missing retirement")
	}
	original := s.task("2")
	tr = original.Repos["web"]
	tr.Delivery.Target = "other"
	if e := w.deliveryReady(original, "web", g); e == nil {
		t.Fatal("unknown formal branch")
	}
	tr.Delivery.Target = "main"
	brokenRecord(t, w, "tasks/1/task.yaml", func() error { return w.deliveryReady(original, "web", g) })
	for _, args := range [][]string{{"rev-parse", "--quiet"}, {"log", "--no-show-signature"}} {
		e := inheritedPush(rejectGit(t, w, 1, args...).git(b), tr, map[string]string{"main": gitTest(t, repo, "rev-parse", "main")}, child, Object{})
		if e == nil {
			t.Fatal(args)
		}
	}
	gitTest(t, b, "commit", "--allow-empty", "-qm", "dev-mgmt: local preview only")
	tr.Origin.Tip = gitTest(t, b, "rev-parse", "HEAD")
	wantError(t, inheritedPush(g, tr, nil, tr.Origin.Tip, Object{}), "临时快照")
	tr.Origin.Tip = parent
	if e := os.Rename(s.tree("1", "web"), s.file("unavailable")); e != nil {
		t.Fatal(e)
	}
	if _, e := taskDependency(w, req); e == nil {
		t.Fatal("missing source checkout")
	}
	must(t, os.Rename(s.file("unavailable"), s.tree("1", "web")))
	gitTest(t, b, "rebase", "--onto", "main", parent)
	_, e := taskDependency(w, req)
	wantError(t, e, "未包含")
}
