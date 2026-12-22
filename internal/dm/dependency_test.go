package dm

import (
	"path/filepath"
	"strings"
	"testing"
)

func (s sandbox) receiptFor(id, head, target, state, merged string) Object {
	tr := s.task(id).Repos["web"]
	return s.ok("lead", "git review", Object{"id": id, "repo": "web", "platform": "gitlab", "state": state, "source_branch": tr.Delivery.Source, "target_branch": target, "head": head, "url": "https://example.invalid/team/project/-/merge_requests/" + id, "evidence": "isolated fixture", "merge_commit": merged})
}

func TestDerivedPushBeforeMergeAndTransfer(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a := changeCommit(t, s.tree("1", "web"), "a.txt", "pushed")
	s.publish("1")
	s.receiptFor("1", a, "main", "open", "")
	local := changeCommit(t, s.tree("1", "web"), "extra", "private")
	s.derive("1", "2", "local")
	b := changeCommit(t, s.tree("2", "web"), "b", "speed")
	in := Object{"id": "2", "repo": "web", "account": "mock"}
	plan := s.ok("dev-2", "git push", in)
	if !strings.Contains(plan["inherited_commits"].(string), local) || strings.Contains(plan["commits"].(string), local) {
		t.Fatal(plan)
	}
	in["plan"], in["confirm"] = plan["plan"], true
	s.refused("dev-2", "git push", in, "INHERITED_COMMITS")
	if gitTest(t, remote, "for-each-ref", "refs/heads/perf") != "" {
		t.Fatal("preflight published private code")
	}
	in["include_inherited"] = true
	s.ok("dev-2", "git push", in)
	if gitTest(t, remote, "rev-parse", "perf/2") != b || gitTest(t, remote, "rev-parse", "feat/1") != a {
		t.Fatal("wrong publication")
	}
	w := s.workspace("lead")
	check := func() error { return w.checkDelivery(s.task("2"), "web", at(s.tree("2", "web"))) }
	wantError(t, check(), "尚未核实合入")
	s.refused("dev-2", "git sync", Object{"id": "2", "repo": "web", "base_id": gitTest(t, repo, "rev-parse", "main"), "confirm": true}, "尚未核实")
	act := Object{"id": "2", "repo": "web"}
	if s.ok("dev-2", "task dependency", act)["satisfied"] != false {
		t.Fatal("open parent")
	}
	act["action"] = "inherit"
	s.fail("dev-2", "task dependency", act)
	s.fail("lead", "task dependency", act)
	act["evidence"] = "用户同意选型与提速一起交付，已复验"
	act["action"] = "independent"
	s.refused("lead", "task dependency", act, "仍包含")
	act["action"] = "inherit"
	act["plan"] = s.ok("lead", "task dependency", act)["plan"]
	act["confirm"] = true
	file := filepath.Join(s.tree("1", "web"), "dirty")
	write(t, file, "user edit")
	s.refused("lead", "task dependency", act, "本地文件")
	gitTest(t, s.tree("1", "web"), "add", "dirty")
	gitTest(t, s.tree("1", "web"), "commit", "-qm", "new feedback")
	s.refused("lead", "task dependency", act, "新提交")
	gitTest(t, s.tree("2", "web"), "merge", "--no-edit", "feat/1")
	s.refused("lead", "task dependency", act, "PLAN_CHANGED")
	act["confirm"] = false
	act["plan"] = s.ok("lead", "task dependency", act)["plan"]
	act["confirm"] = true
	s.ok("lead", "task dependency", act)
	must(t, check())
	if s.task("2").Parent != "1" {
		t.Fatal("lost origin")
	}
}

func TestDerivedParentSyncAfterSquash(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	first := changeCommit(t, a, "a.txt", "first")
	s.publish("1")
	s.derive("1", "2", "")
	changeCommit(t, b, "b.txt", "speed")
	newA := changeCommit(t, a, "a.txt", "updated")
	s.publish("1")
	sync := Object{"id": "2", "repo": "web", "parent_version": "working", "base_id": newA, "confirm": true}
	s.fail("dev-2", "git sync", sync)
	sync["parent_version"] = "pushed"
	s.ok("dev-2", "git sync", sync)
	if r := s.task("2").Repos["web"]; r.Start != first || r.Origin.Tip != newA || content(t, filepath.Join(b, "a.txt")) != "updated" {
		t.Fatal(r)
	}
	gitTest(t, repo, "merge", "--squash", "feat/1")
	gitTest(t, repo, "commit", "-qm", "land A as one")
	merged := gitTest(t, repo, "rev-parse", "HEAD")
	gitTest(t, repo, "push", "origin", "main")
	s.receiptFor("1", newA, "main", "merged", merged)
	delete(sync, "parent_version")
	sync["base_id"], sync["strategy"], sync["replay_from"] = merged, "rebase", first
	s.refused("dev-2", "git sync", sync, "replay_from")
	sync["replay_from"] = newA
	s.ok("dev-2", "git sync", sync)
	if gitTest(t, b, "rev-list", "--count", "main..HEAD") != "1" || gitTest(t, b, "diff", "--name-only", "main...HEAD") != "b.txt" || gitTest(t, a, "rev-parse", "HEAD") != newA {
		t.Fatal("replayed parent or moved it")
	}
	if x := s.task("2").Repos["web"]; x.Origin.Landed != merged || x.Origin.Tip != newA {
		t.Fatal(x)
	}
	s.publish("2")
	s.fail("dev-2", "git sync", sync)
	delete(sync, "replay_from")
	if got := s.ok("dev-2", "git sync", sync); got["action"] != "unchanged" {
		t.Fatal(got)
	}
}

func TestDerivedIndependent(t *testing.T) {
	s, _, _ := remoteSandbox(t)
	a := changeCommit(t, s.tree("1", "web"), "a", "old")
	s.derive("1", "2", "local")
	b := s.tree("2", "web")
	changeCommit(t, b, "b", "unrelated")
	gitTest(t, b, "rebase", "--onto", "main", a)
	s.refused("dev-2", "git push", Object{"id": "2", "repo": "web", "account": "mock"}, "边界")
	in := Object{"id": "2", "repo": "web", "action": "independent", "evidence": "已从主干重新验证，不再使用原接口"}
	in["plan"] = s.ok("lead", "task dependency", in)["plan"]
	in["confirm"] = true
	s.ok("lead", "task dependency", in)
	s.publish("2")
	if s.ok("lead", "task dependency", Object{"id": "2", "repo": "web"})["satisfied"] != true {
		t.Fatal("independent not ready")
	}
	s.fail("lead", "task dependency", Object{"id": "1", "repo": "web"})
	s.fail("lead", "task dependency", Object{"id": "2", "repo": "web", "action": "unknown", "evidence": "test"})
}
