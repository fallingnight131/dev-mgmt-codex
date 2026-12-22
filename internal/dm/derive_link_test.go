package dm

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestDeriveLegacyLinkIsExplicit(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	parent := changeCommit(t, s.tree("1", "web"), "selection", "v1")
	s.publish("1")
	s.create("3", "web")
	s.bind("dev-2", "2")
	s.ok("lead", "task create", s.confirmTask(Object{"title": "旧版派生", "repositories": Object{"web": Object{"branch": "perf/2", "base": "feat/1", "target": "main"}}, "depends_on": []string{"1", "3"}}, "2", "dev-2"))
	w := s.workspace("lead")
	b := s.tree("2", "web")
	child := changeCommit(t, b, "speed", "fast")
	s.refused("dev-2", "git push", Object{"id": "2", "repo": "web", "account": "mock"}, "task link")
	in := Object{"id": "2", "from_task": "1", "evidence": "确认选型为代码来源，无服务依赖"}
	s.fail("dev-2", "task link", in)
	s.fail("lead", "task link", Object{"id": "unknown"})
	s.fail("lead", "task link", Object{"id": "2", "from_task": "1"})
	s.refused("lead", "task link", Object{"id": "2", "from_task": "3", "evidence": "runtime only"}, "运行依赖")
	if len(s.ok("lead", "task close", Object{"id": "1"})["descendants"].([]any)) != 0 {
		t.Fatal("implicitly linked")
	}
	in["plan"] = s.ok("lead", "task link", in)["plan"]
	in["confirm"] = true
	write(t, filepath.Join(b, "manual"), "keep")
	changeCommit(t, s.tree("1", "web"), "selection", "v2")
	s.refused("lead", "task link", in, "PLAN_CHANGED")
	for _, args := range [][]string{{"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/feat/1^{commit}"}, {"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/perf/2^{commit}"}, {"merge-base", "--is-ancestor"}} {
		if _, err := linkTask(rejectGit(t, w, 1, args...), legacyLinkArgs{ID: "2", Parent: "1", Evidence: "checked"}); err == nil {
			t.Fatal(args)
		}
	}
	in["confirm"] = false
	in["plan"] = s.ok("lead", "task link", in)["plan"]
	in["confirm"] = true
	s.ok("lead", "task link", in)
	got := s.task("2")
	if got.Parent != "1" || got.Repos["web"].Origin.Tip != parent || !slices.Equal(got.Depends, []string{"3"}) || got.Repos["web"].Base != "main" || gitTest(t, repo, "rev-parse", "perf/2") != child || content(t, filepath.Join(b, "manual")) != "keep" {
		t.Fatal(got)
	}
	s.publish("2")
	s.fail("lead", "task link", in)
}

func TestDerivedSharedAfterSquash(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a := s.tree("1", "web")
	first := changeCommit(t, a, "selection", "one")
	s.publish("1")
	s.derive("1", "2", "pushed")
	b := s.tree("2", "web")
	changeCommit(t, b, "speed", "fast")
	published := s.publish("2")
	latest := changeCommit(t, a, "selection", "two")
	s.publish("1")
	gitTest(t, repo, "merge", "--squash", "feat/1")
	gitTest(t, repo, "commit", "-qm", "merged A")
	base := gitTest(t, repo, "rev-parse", "HEAD")
	gitTest(t, repo, "push", "origin", "main")
	s.receiptFor("1", latest, "main", "merged", base)
	w := s.workspace("lead")
	wantError(t, w.checkDelivery(s.task("2"), "web", at(b)), "已改写")
	sync := Object{"id": "2", "repo": "web", "confirm": true, "base_id": base, "replay_from": first, "strategy": "rebase"}
	s.refused("dev-2", "git sync", sync, "SHARED_BRANCH")
	sync["strategy"] = "merge"
	write(t, filepath.Join(b, "manual"), "keep")
	gitTest(t, b, "add", "manual")
	write(t, filepath.Join(b, "manual"), "working")
	s.refused("dev-2", "git sync", sync, "MERGE_REVIEW_REQUIRED")
	if gitTest(t, b, "rev-parse", "HEAD") != published || gitTest(t, b, "show", ":manual") != "keep" || content(t, filepath.Join(b, "manual")) != "working" {
		t.Fatal("conflict touched user changes")
	}
	// The developer has now reviewed the add/add conflict and accepted
	// the landed version. A subsequent sync records the actual base.
	changeCommit(t, b, "manual", "working")
	if _, code, _ := at(b).exec(nil, "merge", "--no-edit", "main"); code != 1 {
		t.Fatal("expected a real add/add conflict")
	}
	gitTest(t, b, "restore", "--source=main", "--staged", "--worktree", "--", "selection")
	gitTest(t, b, "commit", "--no-edit", "-q")
	s.ok("dev-2", "git sync", sync)
	if gitTest(t, b, "diff", "--name-only", "main...HEAD") != "manual\nspeed" || content(t, filepath.Join(b, "selection")) != "two" {
		t.Fatal("A drift")
	}
	must(t, w.checkDelivery(s.task("2"), "web", at(b)))
	final := s.publish("2")
	if ok, e := at(b).ancestor(published, final); !ok || e != nil || gitTest(t, remote, "rev-parse", "perf/2") != final {
		t.Fatal("published history was rewritten")
	}
}

func TestDeriveCustomAndMissingSource(t *testing.T) {
	s, _, remote := remoteSandbox(t)
	a := s.tree("1", "web")
	first := changeCommit(t, a, "selection", "v1")
	s.publish("1")
	changeCommit(t, a, "selection", "v2")
	in := deriveInput("1", "2", "commit")
	r := in["repositories"].(Object)["web"].(Object)
	for _, rev := range []string{"", "main", "0000000000000000000000000000000000000000"} {
		r["from_commit"] = rev
		s.fail("lead", "task plan", in)
	}
	r["from_commit"], r["from_version"] = first, "local"
	s.fail("lead", "task plan", in)
	r["from_version"] = "commit"
	s.bind("dev-2", "2")
	s.ok("lead", "task create", s.confirmTask(in, "2", "dev-2"))
	if s.task("2").Repos["web"].Start != first {
		t.Fatal("incorrect start")
	}
	gitTest(t, remote, "update-ref", "-d", "refs/heads/feat/1", first)
	changeCommit(t, s.tree("2", "web"), "speed", "fast")
	p := Object{"id": "2", "repo": "web", "account": "mock"}
	out := s.ok("dev-2", "git push", p)
	if out["inherited_commits"] == nil {
		t.Fatal("missing source not disclosed")
	}
	p["plan"], p["confirm"] = out["plan"], true
	s.refused("dev-2", "git push", p, "INHERITED_COMMITS")
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("1", "single", true)))
	s.refused("lead", "task dependency", Object{"id": "2", "repo": "web", "action": "inherit", "evidence": "review"}, "新提交")
	s.fail("dev-2", "git sync", Object{"id": "2", "repo": "web", "confirm": true, "base_id": first, "parent_version": "local"})
}
