package dm

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncPlanScopeAndStrategy(t *testing.T) {
	s, repo, b := syncFixture(t)
	w := s.workspace("lead")
	actor := "dev-2"
	query := Object{"id": "2", "repo": "web"}
	s.fail("ops", "git sync-plan", query)
	s.fail("lead", "git sync-plan", Object{"id": "2", "repo": "missing"})
	s.fail("lead", "git sync-plan", Object{"id": "404", "repo": "web"})
	s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web", "replay_from": gitTest(t, b, "rev-parse", "HEAD^")}, "不能跳过")
	s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web", "strategy": "pull"}, "策略")
	s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web", "shared": true, "strategy": "rebase"}, "SHARED_BRANCH")
	if plan := s.planSync("2", Object{"shared": true}); plan["action"] != "merge" || plan["fetch_base"] != "main" {
		t.Fatal(plan)
	}
	cat, e := w.catalog()
	must(t, e)
	r := cat.Repos["web"]
	r.Overrides = map[string]map[string]any{"git": {"sync_strategy": "merge"}}
	cat.Repos["web"] = r
	must(t, w.save("repositories.yaml", cat))
	req := Object{}
	p := s.planSync("2", req)
	if p["action"] != "merge" || len(p["suggested_order"].([]any)) != 1 {
		t.Fatal(p)
	}
	req["strategy"] = "rebase"
	s.refused(actor, "git sync", req, "PLAN_CHANGED")
	p = s.planSync("2", req)
	if p["action"] != "rebase" || p["replay_from"] == nil {
		t.Fatal(p)
	}
	write(t, filepath.Join(b, "mine"), "keep")
	s.refused(actor, "git sync", req, "PLAN_CHANGED")
	p = s.planSync("2", req)
	write(t, filepath.Join(b, "mine"), "newer")
	s.refused(actor, "git sync", req, "PLAN_CHANGED")
	if p["local_changes"] == nil || content(t, filepath.Join(b, "mine")) != "newer" {
		t.Fatal("local edit lost")
	}
	delete(req, "strategy")
	s.planSync("2", req)
	s.ok(actor, "git sync", req)
	newer := changeCommit(t, repo, "another", "another contributor")
	req = Object{"strategy": "rebase"}
	s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web", "strategy": "rebase"}, "合并提交")
	w.Config.Git.Sync = "rebase"
	r.Overrides = nil
	cat.Repos["web"] = r
	must(t, w.save("repositories.yaml", cat))
	delete(req, "strategy")
	p = s.planSync("2", req)
	if p["action"] != "merge" || !strings.Contains(p["reason"].(string), "合并提交") || p["base_id"] != newer {
		t.Fatal(p)
	}
	gitTest(t, repo, "remote", "set-url", "origin", s.file("other.git"))
	s.refused(actor, "git sync", req, "目标远端绑定")
}

func TestSyncPlanPublishedGrandchild(t *testing.T) {
	s, _, _ := syncFixture(t)
	parent := Object{}
	s.planSync("1", parent)
	s.derive("2", "3", "local")
	changeCommit(t, s.tree("3", "web"), "cache", "faster")
	s.refused("dev-1", "git sync", parent, "PLAN_CHANGED")
	s.planSync("1", parent)
	push := Object{"id": "3", "repo": "web", "account": "mock"}
	push["plan"] = s.ok("dev-3", "git push", push)["plan"]
	push["confirm"], push["include_inherited"] = true, true
	s.ok("dev-3", "git push", push)
	s.refused("dev-1", "git sync", parent, "PLAN_CHANGED")
	plan := s.planSync("1", parent)
	if plan["action"] != "merge" || plan["shared"] != true || len(plan["downstream"].([]any)) != 2 || plan["shared_downstream"].([]any)[0] != "3" {
		t.Fatal(plan)
	}
	parent["strategy"] = "rebase"
	s.refused("dev-1", "git sync", parent, "SHARED_BRANCH")
	delete(parent, "strategy")
	a := s.tree("1", "web")
	before := gitTest(t, a, "rev-parse", "HEAD")
	s.ok("dev-1", "git sync", parent)
	if gitTest(t, a, "rev-parse", "HEAD^1") != before {
		t.Fatal("published parent history rewritten")
	}
}

func TestSyncPlanRebasedSharedLanding(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	tip := changeCommit(t, a, "parent", "A")
	s.publish("1")
	s.derive("1", "2", "pushed")
	changeCommit(t, b, "speed", "B")
	changeCommit(t, repo, "new", "C")
	gitTest(t, repo, "push", "origin", "main")
	req := Object{}
	s.planSync("2", req)
	s.ok("dev-2", "git sync", req)
	mapped := gitTest(t, b, "rev-parse", "HEAD^")
	push := Object{"id": "2", "repo": "web", "account": "mock"}
	push["plan"] = s.ok("dev-2", "git push", push)["plan"]
	push["confirm"], push["include_inherited"] = true, true
	s.ok("dev-2", "git push", push)
	gitTest(t, repo, "merge", "--no-edit", "feat/1")
	gitTest(t, repo, "push", "origin", "main")
	dep := s.ok("lead", "task dependency", Object{"id": "2", "repo": "web"})
	if dep["satisfied"] != true || dep["needs_reconcile"] != true || dep["applied_tip"] != mapped {
		t.Fatal(dep)
	}
	req = Object{}
	p := s.planSync("2", req)
	if p["action"] != "merge" || p["mode"] != "landing" || p["rewritten"] != true {
		t.Fatal(p)
	}
	s.ok("dev-2", "git sync", req)
	pre := s.ok("dev-2", "git push", Object{"id": "2", "repo": "web", "account": "mock"})
	if strings.Contains(pre["commits"].(string), mapped) || strings.Contains(pre["commits"].(string), tip) || pre["inherited_commits"] != nil || gitTest(t, b, "diff", "--name-only", "main...HEAD") != "speed" {
		t.Fatal(pre)
	}
	s.publish("2")
	must(t, s.workspace("lead").checkDelivery(s.task("2"), "web", at(b)))
}

func TestSyncPlanClosedParentAndEmptyPatches(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	changeCommit(t, a, "also", "same")
	gitTest(t, a, "commit", "--allow-empty", "-qm", "intentionally empty parent")
	tip := s.publish("1")
	s.derive("1", "2", "pushed")
	in := Object{}
	if p := s.planSync("2", in); p["action"] != "unchanged" || p["mode"] != "pending" {
		t.Fatal(p)
	}
	s.ok("dev-2", "git sync", in)
	if s.task("2").Repos["web"].Origin.Main != "" {
		t.Fatal("unchanged sync invalidated parent review")
	}
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("1", "single", true)))
	changeCommit(t, repo, "unrelated", "other")
	changeCommit(t, repo, "also", "same")
	in = Object{}
	if p := s.planSync("2", in); p["parent_head"] != nil || p["action"] != "rebase" {
		t.Fatal(p)
	}
	s.ok("dev-2", "git sync", in)
	o := s.task("2").Repos["web"].Origin
	if o.Tip != tip || o.Applied != gitTest(t, b, "rev-parse", "HEAD") || gitTest(t, b, "rev-list", "--count", "main..HEAD") != "2" || gitTest(t, remote, "rev-parse", "feat/1") != tip {
		t.Fatal("empty commit boundary lost", o)
	}
	push := Object{"id": "2", "repo": "web", "account": "mock"}
	s.refused("dev-2", "git push", push, "无独立提交")
	changeCommit(t, b, "own", "B")
	pre := s.ok("dev-2", "git push", push)
	if strings.Contains(pre["commits"].(string), o.Applied) || !strings.Contains(pre["inherited_commits"].(string), o.Applied) {
		t.Fatal(pre)
	}
	if dep := s.ok("lead", "task dependency", Object{"id": "2", "repo": "web"}); dep["satisfied"] != false || dep["parent_state"] != "closed" {
		t.Fatal(dep)
	}
}
