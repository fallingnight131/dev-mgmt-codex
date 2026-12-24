package dm

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func publishedBranch(t *testing.T) (sandbox, string, string, string) {
	t.Helper()
	s, repo, remote := remoteSandbox(t)
	a := s.tree("1", "web")
	changeCommit(t, a, "feature", "first")
	old := s.publish("1")
	s.receiptFor("1", old, "main", "open", "")
	changeCommit(t, repo, "upstream", "new API")
	gitTest(t, repo, "push", "origin", "main")
	return s, repo, remote, old
}

func TestSharedSoloRebase(t *testing.T) {
	s, repo, remote, old := publishedBranch(t)
	dev, a := "dev-1", s.tree("1", "web")
	w := s.workspace(dev)
	prev := s.task("1").Repos["web"]
	fetch := Object{"repo": "web", "base": "origin/feat/1", "confirm": true}
	s.ok("lead", "git fetch", fetch)
	gitTest(t, repo, "config", "rebase.updateRefs", "true")
	gitTest(t, repo, "branch", "unrelated", old)
	q := Object{}
	if p := s.planSync("1", q); p["action"] != "merge" || p["review"] != prev.Review || p["pushed"] != old {
		t.Fatal(p)
	}
	q["collaboration"] = "solo"
	q["strategy"] = "merge"
	if p := s.planSync("1", q); p["action"] != "merge" || p["recommended"] != "rebase" {
		t.Fatal(p)
	}
	delete(q, "strategy")
	s.refused(dev, "git sync", q, "PLAN_CHANGED")
	p := s.planSync("1", q)
	if p["action"] != "rebase" || p["replay_count"] != float64(1) || p["rewrite"].(Object)["expected_remote"] != old {
		t.Fatal(p)
	}
	s.refused(dev, "git sync", q, "REWRITE_AUTHORIZATION_REQUIRED")
	q["rewrite_authorized"] = true
	delete(q, "plan")
	s.refused(dev, "git sync", q, "REWRITE_AUTHORIZATION_REQUIRED")
	s.planSync("1", q)
	partialChanges(t, a)
	s.refused(dev, "git sync", q, "PLAN_CHANGED")
	s.planSync("1", q)
	if gitTest(t, a, "rev-parse", "HEAD") != old {
		t.Fatal("preflight moved branch")
	}
	synced := s.ok(dev, "git sync", q)
	after := gitTest(t, a, "rev-parse", "HEAD")
	if after == old || after != synced["after"] || gitTest(t, a, "rev-parse", "HEAD^") != q["base_id"] ||
		gitTest(t, a, "rev-parse", "unrelated") != old || gitTest(t, remote, "rev-parse", "feat/1") != old {
		t.Fatal("wrong rebase boundary or implicit push", synced)
	}
	verifyChanges(t, a)
	info := s.task("1").Repos["web"]
	if info.Rewrite == nil || info.Rewrite.After != after || info.Pushed != old || info.Review != prev.Review || info.PendingSync != nil {
		t.Fatal(info)
	}
	in := pushArgs{ID: "1", Repo: "web", Account: "test"}
	plan, e := gitPush(w, in)
	must(t, e)
	lease := plan.(Object)["lease"].(*leasePlan)
	if lease.Replaced != "1" || lease.Coordinate || lease.Review != prev.Review {
		t.Fatal(lease)
	}
	in.Plan, in.Confirm = plan.(Object)["plan"].(string), true
	_, e = gitPush(w, in)
	wantError(t, e, "LEASE_AUTHORIZATION_REQUIRED")
	in.ForceWithLease = old[:8]
	_, e = gitPush(w, in)
	wantError(t, e, "LEASE_AUTHORIZATION_REQUIRED")
	in.ForceWithLease = old
	// A compatibility fix after rebasing needs a fresh plan for the new tip.
	write(t, filepath.Join(a, "adapt"), "compatible")
	gitTest(t, a, "add", "adapt")
	gitTest(t, a, "commit", "--only", "-qm", "compatibility", "--", "adapt")
	fixed := gitTest(t, a, "rev-parse", "HEAD")
	_, e = gitPush(w, in)
	wantError(t, e, "PLAN_CHANGED")
	in.Confirm = false
	plan, e = gitPush(w, in)
	must(t, e)
	in.Plan, in.Confirm = plan.(Object)["plan"].(string), true
	observed := interceptGit(t, w, 1, func(c *exec.Cmd) ([]byte, error) {
		want := []string{"push", "--no-follow-tags", "--recurse-submodules=no", "--porcelain", "--force-with-lease=refs/heads/feat/1:" + old, "origin", fixed + ":refs/heads/feat/1"}
		if !slices.Equal(gitArgs(c), want) {
			t.Fatalf("unexpected push %q", gitArgs(c))
		}
		return w.gitOutput(c)
	}, "push")
	r, e := gitPush(observed, in)
	must(t, e)
	if r.(Object)["verified"] != fixed || gitTest(t, remote, "rev-parse", "feat/1") != fixed || gitTest(t, remote, "rev-parse", "main") != q["base_id"] {
		t.Fatal(r)
	}
	info = s.task("1").Repos["web"]
	if info.Rewrite != nil || info.Pushed != fixed || info.Review != prev.Review || info.ReviewHead != old {
		t.Fatal("review should await a platform receipt", info)
	}
	_, e = gitPush(w, in)
	wantError(t, e, "不允许强推")
	if f := s.ok("lead", "git fetch", fetch); f["sha"] != fixed {
		t.Fatal(f)
	}
	s.receiptFor("1", fixed, "main", "open", "")
	verifyChanges(t, a)
	gitTest(t, a, "commit", "-qm", "normal fast-forward")
	next := gitTest(t, a, "rev-parse", "HEAD")
	if s.publish("1") != next {
		t.Fatal("normal push did not resume")
	}
}

func TestSharedLeaseRace(t *testing.T) {
	s, repo, remote, old := publishedBranch(t)
	dev, a := "dev-1", s.tree("1", "web")
	w := s.workspace(dev)
	other := s.file("collaborator")
	gitTest(t, s.dir, "clone", "-q", "--branch", "feat/1", remote, other)
	theirs := changeCommit(t, other, "colleague", "do not lose")
	req := Object{"collaboration": "team", "strategy": "rebase", "rewrite_authorized": true}
	if p := s.planSync("1", req); p["recommended"] != "merge" || p["action"] != "rebase" {
		t.Fatal(p)
	}
	s.refused(dev, "git sync", req, "COORDINATION_REQUIRED")
	req["coordinated"] = true
	s.ok(dev, "git sync", req)
	ours := gitTest(t, a, "rev-parse", "HEAD")
	in := pushArgs{ID: "1", Repo: "web", Account: "test", ForceWithLease: old}
	plan, e := gitPush(w, in)
	must(t, e)
	in.Plan, in.Confirm = plan.(Object)["plan"].(string), true
	_, e = gitPush(w, in)
	wantError(t, e, "COORDINATION_REQUIRED")
	in.Coordinated = true
	race := interceptGit(t, w, 1, func(c *exec.Cmd) ([]byte, error) {
		// Both the real remote AND the tracking ref change after ls-remote.
		gitTest(t, other, "push", "origin", "feat/1")
		gitTest(t, repo, "fetch", "-q", "origin")
		return w.gitOutput(c)
	}, "push")
	_, e = gitPush(race, in)
	wantError(t, e, "git push")
	_, e = gitPush(w, in)
	wantError(t, e, "未登记更新")
	if gitTest(t, remote, "rev-parse", "feat/1") != theirs || gitTest(t, a, "rev-parse", "HEAD") != ours || s.task("1").Repos["web"].Pushed != old {
		t.Fatal("remote or local tip lost")
	}
	gitTest(t, remote, "update-ref", "-d", "refs/heads/feat/1", theirs)
	_, e = gitPush(w, in)
	wantError(t, e, "已被删除")
}

func TestSharedStackImpact(t *testing.T) {
	s, _, remote, old := publishedBranch(t)
	s.derive("1", "2", "pushed")
	b := s.tree("2", "web")
	child := changeCommit(t, b, "child", "second")
	s.publish("2")
	s.receiptFor("2", child, "feat/1", "draft", "")
	s.derive("2", "3", "local")
	c := s.tree("3", "web")
	third := changeCommit(t, c, "third", "private")
	q := Object{"collaboration": "solo"}
	if p := s.planSync("1", q); p["action"] != "merge" || len(p["impact"].([]any)) != 2 {
		t.Fatal(p)
	}
	q["strategy"], q["rewrite_authorized"] = "rebase", true
	plan := s.planSync("1", q)
	affected := plan["impact"].([]any)
	if affected[0].(Object)["review_target"] != "feat/1" || affected[1].(Object)["head"] != third {
		t.Fatal(affected)
	}
	s.refused("dev-1", "git sync", q, "DEPENDENCY_REVIEW_REQUIRED")
	q["impact_acknowledged"] = true
	s.refused("dev-1", "git sync", q, "COORDINATION_REQUIRED")
	q["coordinated"] = true
	changeCommit(t, c, "grandchild", "new")
	s.refused("dev-1", "git sync", q, "PLAN_CHANGED")
	s.planSync("1", q)
	parent := s.ok("dev-1", "git sync", q)["after"]
	push := Object{"id": "1", "repo": "web", "account": "mock"}
	p := s.ok("dev-1", "git push", push)
	push["plan"], push["confirm"], push["force_with_lease"] = p["plan"], true, old
	s.refused("dev-1", "git push", push, "DEPENDENCY_REVIEW_REQUIRED")
	push["impact_acknowledged"] = true
	s.refused("dev-1", "git push", push, "COORDINATION_REQUIRED")
	push["coordinated"] = true
	grandchild := changeCommit(t, c, "more", "more")
	s.refused("dev-1", "git push", push, "PLAN_CHANGED")
	delete(push, "confirm")
	push["plan"] = s.ok("dev-1", "git push", push)["plan"]
	push["confirm"] = true
	s.ok("dev-1", "git push", push)
	if gitTest(t, b, "rev-parse", "HEAD") != child || gitTest(t, remote, "rev-parse", "perf/2") != child || gitTest(t, c, "rev-parse", "HEAD") != grandchild {
		t.Fatal("downstream changed")
	}
	dep := s.ok("lead", "task dependency", Object{"id": "2", "repo": "web"})
	if dep["satisfied"] != false || dep["parent_pushed"] != parent || dep["parent_history_changed"] != true {
		t.Fatal(dep)
	}
	// B deliberately follows the rewritten parent. Only B's work is replayed.
	follow := Object{"parent_version": "pushed", "strategy": "rebase", "collaboration": "solo", "rewrite_authorized": true, "impact_acknowledged": true}
	p = s.planSync("2", follow)
	if p["replay_from"] != old || p["replay_count"] != float64(1) {
		t.Fatal(p)
	}
	s.ok("dev-2", "git sync", follow)
	if gitTest(t, b, "rev-parse", "HEAD^") != parent || gitTest(t, c, "rev-parse", "HEAD") != grandchild {
		t.Fatal("restacked incorrect range")
	}
	push = Object{"id": "2", "repo": "web", "account": "mock"}
	p = s.ok("dev-2", "git push", push)
	if !strings.Contains(p["commits"].(string), "child") || strings.Contains(p["commits"].(string), "feature") || p["inherited_commits"] != nil {
		t.Fatal(p)
	}
	push["plan"], push["force_with_lease"], push["confirm"], push["impact_acknowledged"] = p["plan"], child, true, true
	s.ok("dev-2", "git push", push)
	if content(t, filepath.Join(b, "child")) != "second" || gitTest(t, remote, "rev-parse", "feat/1") != parent {
		t.Fatal("child overwrote parent")
	}
}
