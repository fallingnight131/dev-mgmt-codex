package dm

import (
	"path/filepath"
	"strings"
	"testing"
)

func (s sandbox) planSync(id string, body Object) Object {
	s.t.Helper()
	body["id"], body["repo"] = id, "web"
	delete(body, "plan")
	delete(body, "confirm")
	plan := s.ok("lead", "git sync-plan", body)
	body["base_id"], body["plan"], body["confirm"] = plan["base_id"], plan["plan"], true
	return plan
}

func TestPendingMainPrivateRebase(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	// This user preference must not move other tasks' branches.
	gitTest(t, repo, "config", "rebase.updateRefs", "true")
	changeCommit(t, a, "first", "model")
	tip := changeCommit(t, a, "selection", "feature")
	s.publish("1")
	s.receiptFor("1", tip, "main", "open", "")
	s.derive("1", "2", "pushed")
	changeCommit(t, b, "speed", "faster")
	before := changeCommit(t, b, "extra", "metrics")
	gitTest(t, b, "branch", "other-private-copy", tip)
	partialChanges(t, b)
	main := changeCommit(t, repo, "other", "someone else")
	gitTest(t, repo, "push", "origin", "main")
	in := Object{"base_id": main}
	plan := s.planSync("2", in)
	if plan["action"] != "rebase" || plan["mode"] != "pending" || plan["parent_tip"] != tip || gitTest(t, b, "rev-parse", "HEAD") != before {
		t.Fatal(plan)
	}
	out := s.ok("dev-2", "git sync", in)
	applied := gitTest(t, b, "rev-parse", "HEAD~2")
	if gitTest(t, b, "rev-parse", "other-private-copy") != tip {
		t.Fatal("rebase also updated a different branch")
	}
	if out["applied_tip"] != applied || applied == tip || gitTest(t, b, "rev-list", "--count", "main..HEAD") != "4" || gitTest(t, a, "rev-parse", "HEAD") != tip || gitTest(t, remote, "rev-parse", "feat/1") != tip {
		t.Fatal("incorrect split or moved A", out)
	}
	if gitTest(t, b, "rev-parse", out["recovery_ref"].(string)) != before || content(t, filepath.Join(b, "other")) != "someone else" {
		t.Fatal("missing recovery ref or main")
	}
	verifyChanges(t, b)
	dep := s.ok("lead", "task dependency", Object{"id": "2", "repo": "web"})
	if dep["satisfied"] != false || dep["applied_tip"] != applied || dep["start"] != tip || dep["synced_main"] != main {
		t.Fatal(dep)
	}
	wantError(t, s.workspace("lead").checkDelivery(s.task("2"), "web", at(b)), "尚未核实合入")
	push := Object{"id": "2", "repo": "web", "account": "mock"}
	pre := s.ok("dev-2", "git push", push)
	if strings.Contains(pre["commits"].(string), "selection") || !strings.Contains(pre["commits"].(string), "speed") || !strings.Contains(pre["inherited_commits"].(string), applied) {
		t.Fatal(pre)
	}
	push["confirm"], push["plan"] = true, pre["plan"]
	s.refused("dev-2", "git push", push, "INHERITED_COMMITS")
	push["include_inherited"] = true
	s.ok("dev-2", "git push", push)
	if gitTest(t, remote, "rev-parse", "perf/2") != gitTest(t, b, "rev-parse", "HEAD") || gitTest(t, remote, "rev-parse", "main") != main {
		t.Fatal("wrong remote target")
	}
}

func TestPendingMainSharedMerge(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	tip := changeCommit(t, a, "selection", "alpha")
	s.publish("1")
	s.derive("1", "2", "pushed")
	changeCommit(t, b, "speed", "faster")
	old := s.publish("2")
	other := s.file("other")
	gitTest(t, s.dir, "clone", "-q", remote, other)
	newer := changeCommit(t, other, "third", "their code")
	gitTest(t, other, "push", "origin", "main")
	original := gitTest(t, repo, "rev-parse", "HEAD")
	f := s.ok("lead", "git fetch", Object{"repo": "web", "base": "main", "confirm": true})
	if f["sha"] != newer {
		t.Fatal(f)
	}
	req := Object{"base_id": newer}
	plan := s.planSync("2", req)
	if plan["action"] != "merge" || plan["shared"] != true || plan["parent_shared"] != true {
		t.Fatal(plan)
	}
	req["strategy"] = "rebase"
	s.refused("dev-2", "git sync", req, "SHARED_BRANCH")
	delete(req, "strategy")
	result := s.ok("dev-2", "git sync", req)
	if result["action"] != "merge" || gitTest(t, b, "rev-parse", "HEAD^1") != old || gitTest(t, b, "rev-parse", "HEAD^2") != newer || gitTest(t, repo, "rev-parse", "HEAD") != original {
		t.Fatal("expected a new merge in B only", result)
	}
	dep := s.ok("lead", "task dependency", Object{"id": "2", "repo": "web"})
	if dep["satisfied"] != false || dep["applied_tip"] != tip || dep["synced_main"] != newer {
		t.Fatal(dep)
	}
	again := s.planSync("2", req)
	if again["action"] != "unchanged" {
		t.Fatal(again)
	}
	s.ok("dev-2", "git sync", req)
	p := s.ok("dev-2", "git push", Object{"id": "2", "repo": "web", "account": "mock"})
	changes := p["commits"].(string)
	lines := strings.Split(changes, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], gitTest(t, b, "rev-parse", "HEAD")+" ") || !strings.HasPrefix(lines[1], old+" ") || p["inherited_commits"] != nil {
		t.Fatal(p)
	}
	updated := s.publish("2")
	if gitTest(t, remote, "rev-parse", "perf/2") != updated || gitTest(t, remote, "rev-parse", "main") != newer {
		t.Fatal("bad remote")
	}
	gitTest(t, other, "fetch", "origin", "feat/1")
	gitTest(t, other, "merge", "--no-edit", "FETCH_HEAD")
	gitTest(t, other, "push", "origin", "main")
	s.ok("lead", "git fetch", Object{"repo": "web", "base": "main", "confirm": true})
	req = Object{}
	if p := s.planSync("2", req); p["mode"] != "landing" || p["action"] != "merge" {
		t.Fatal(p)
	}
	s.ok("dev-2", "git sync", req)
	if gitTest(t, b, "diff", "--name-only", "origin/main...HEAD") != "speed" || s.task("2").Repos["web"].Origin.Landed == "" {
		t.Fatal("main delta should only contain B")
	}
	must(t, s.workspace("lead").checkDelivery(s.task("2"), "web", at(b)))
}

func TestStackPrivateParentFirst(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	tip := changeCommit(t, a, "selection", "original")
	s.derive("1", "2", "local")
	before := changeCommit(t, b, "speed", "faster")
	main := changeCommit(t, repo, "other", "C")
	req := Object{}
	p := s.planSync("2", req)
	if order := p["suggested_order"].([]any); len(order) != 2 || order[0] != "1" || order[1] != "2" || p["base_id"] != main {
		t.Fatal(p)
	}
	parent := Object{}
	next := s.planSync("1", parent)
	if next["action"] != "rebase" || next["downstream"].([]any)[0] != "2" {
		t.Fatal(next)
	}
	s.refused("dev-2", "git sync", parent, "WRITER_MISMATCH")
	s.refused("dev-1", "git sync", Object{"id": "1", "repo": "web", "base_id": main, "confirm": true}, "下游任务")
	s.ok("dev-1", "git sync", parent)
	newA := gitTest(t, a, "rev-parse", "HEAD")
	if gitTest(t, b, "rev-parse", "HEAD") != before || newA == tip {
		t.Fatal("implicit child move or missing parent change")
	}
	s.refused("dev-2", "git sync", req, "PLAN_CHANGED")
	child := Object{"parent_version": "local"}
	plan := s.planSync("2", child)
	if plan["replay_from"] != tip || plan["base_id"] != newA || plan["action"] != "rebase" {
		t.Fatal(plan)
	}
	s.ok("dev-2", "git sync", child)
	tr := s.task("2").Repos["web"]
	if gitTest(t, b, "rev-parse", "HEAD^") != newA || gitTest(t, b, "rev-list", "--count", "main..HEAD") != "2" || tr.Origin.Tip != newA || tr.Start != tip || tr.Origin.Landed != "" {
		t.Fatal("child range not restacked", tr)
	}
	wantError(t, s.workspace("lead").checkDelivery(s.task("2"), "web", at(b)), "尚未核实合入")
}

func TestPendingMainRepeatedAndLanded(t *testing.T) {
	for _, squashed := range []bool{false, true} {
		label := "merge"
		if squashed {
			label = "squash"
		}
		t.Run(label, func(t *testing.T) {
			s, repo, _ := remoteSandbox(t)
			a, b := s.tree("1", "web"), s.tree("2", "web")
			tip := changeCommit(t, a, "selection", "alpha")
			s.publish("1")
			s.derive("1", "2", "pushed")
			changeCommit(t, b, "speed", "faster")
			applied := tip
			for _, name := range []string{"C1", "C2"} {
				base := changeCommit(t, repo, name, "their change")
				req := Object{}
				s.planSync("2", req)
				s.ok("dev-2", "git sync", req)
				tr := s.task("2").Repos["web"]
				if tr.Origin.Applied == applied || tr.Origin.Applied != gitTest(t, b, "rev-parse", "HEAD^") || tr.Origin.Tip != tip || tr.Origin.Main != base || tr.Origin.Landed != "" {
					t.Fatal(tr)
				}
				applied = tr.Origin.Applied
			}
			if squashed {
				gitTest(t, repo, "merge", "--squash", "feat/1")
				landed := changeCommit(t, repo, "receipt", "squashed")
				s.receiptFor("1", tip, "main", "merged", landed)
			} else {
				gitTest(t, repo, "merge", "--no-edit", "feat/1")
			}
			wantError(t, s.workspace("lead").checkDelivery(s.task("2"), "web", at(b)), "已改写")
			req := Object{}
			if plan := s.planSync("2", req); plan["replay_from"] != applied || plan["mode"] != "landing" {
				t.Fatal(plan)
			}
			req["replay_from"] = tip
			s.refused("dev-2", "git sync", req, "replay_from")
			req["replay_from"] = applied
			s.ok("dev-2", "git sync", req)
			tr := s.task("2").Repos["web"]
			if gitTest(t, b, "rev-list", "--count", "main..HEAD") != "1" || gitTest(t, b, "diff", "--name-only", "main...HEAD") != "speed" || tr.Origin.Landed != req["base_id"] || tr.Origin.Applied != "" || tr.Origin.Main != "" || tr.Start != tip {
				t.Fatal(tr)
			}
			must(t, s.workspace("lead").checkDelivery(s.task("2"), "web", at(b)))
		})
	}
}
