package dm

import (
	"strings"
	"testing"
)

func TestSyncDependencyResolution(t *testing.T) {
	for _, mode := range []string{"inherit", "independent"} {
		t.Run(mode, func(t *testing.T) {
			s, repo, b := syncFixture(t)
			w := s.workspace("dev-2")
			_, e := gitSync(w, s.plannedSyncArgs("rebase"))
			must(t, e)
			tr := s.task("2").Repos["web"]
			mapped := tr.Origin.Applied
			act := Object{"id": "2", "repo": "web", "action": mode, "evidence": "确认当前交付范围，已验证本地功能与改动"}
			if mode == "independent" {
				s.refused("lead", "task dependency", act, "仍包含")
				gitTest(t, b, "rebase", "--onto", "main", mapped)
			}
			act["plan"] = s.ok("lead", "task dependency", act)["plan"]
			act["confirm"] = true
			s.ok("lead", "task dependency", act)
			main := changeCommit(t, repo, "third", "another change")
			req := Object{}
			plan := s.planSync("2", req)
			if plan["base_id"] != main || plan["action"] != "rebase" {
				t.Fatal(plan)
			}
			s.ok("dev-2", "git sync", req)
			tr = s.task("2").Repos["web"]
			if tr.Synced != main || tr.Origin.Resolution != mode {
				t.Fatal(tr)
			}
			must(t, s.workspace("lead").checkDelivery(s.task("2"), "web", at(b)))
			push := Object{"id": "2", "repo": "web", "account": "mock"}
			p := s.ok("dev-2", "git push", push)
			if mode == "inherit" {
				if tr.Origin.Applied == mapped || tr.Origin.Applied != gitTest(t, b, "rev-parse", "HEAD^") || plan["mode"] != "combined" || !strings.Contains(p["inherited_commits"].(string), tr.Origin.Applied) {
					t.Fatal(p)
				}
				s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web", "parent_version": "local"}, "交付范围")
				return
			}
			if p["inherited_commits"] != nil || gitTest(t, b, "diff", "--name-only", "main...HEAD") != "speed" {
				t.Fatal(p)
			}
			gitTest(t, b, "merge", "--no-edit", "feat/1")
			s.refused("dev-2", "git push", push, "原始父提交再次出现")
		})
	}
}

func TestSyncDependencyParentMerge(t *testing.T) {
	s, repo, b := syncFixture(t)
	w := s.workspace("dev-2")
	_, e := gitSync(w, s.plannedSyncArgs("merge"))
	must(t, e)
	a := s.tree("1", "web")
	more := changeCommit(t, a, "feedback", "A2")
	req := Object{"parent_version": "local"}
	p := s.planSync("2", req)
	if p["base_id"] != more || p["action"] != "merge" || !strings.Contains(p["reason"].(string), "此前") {
		t.Fatal(p)
	}
	req["strategy"] = "rebase"
	s.refused("dev-2", "git sync", req, "不包含已同步主干")
	delete(req, "strategy")
	s.ok("dev-2", "git sync", req)
	main := gitTest(t, repo, "rev-parse", "main")
	if gitTest(t, b, "rev-parse", "HEAD^2") != more || s.task("2").Repos["web"].Origin.Main != main || gitTest(t, b, "merge-base", "HEAD", "main") != main {
		t.Fatal("the parent's update dropped main")
	}
	gitTest(t, a, "merge", "--no-edit", "main")
	push := s.ok("dev-2", "git push", Object{"id": "2", "repo": "web", "account": "mock"})
	if strings.Contains(push["commits"].(string), "fixture other") || strings.Contains(push["commits"].(string), "fixture feedback") {
		t.Fatal(push)
	}
}

func TestSyncDependencyDraft(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	tip := changeCommit(t, a, "selection", "A")
	s.publish("1")
	s.derive("1", "2", "pushed")
	changeCommit(t, b, "speed", "B")
	s.publish("2")
	main := changeCommit(t, repo, "other", "C")
	req := Object{}
	s.planSync("2", req)
	s.ok("dev-2", "git sync", req)
	head := s.publish("2")
	m := &forgeMock{child: true, head: head, main: main, parent: tip, target: "main"}
	args := forgeArgs{ID: "2", Repo: "web", Host: "example.invalid", Project: "team/project", Platform: "github", Account: "tester", Action: "create", Title: "提速", Body: "核实独立同步后的改动", Verification: "已验证", Draft: true, ReviewTarget: "feat/1"}
	root, e := platformRoot(args)
	must(t, e)
	f := forge{m, root, args}
	_, e = f.review(s.workspace("lead"), s.task("2"))
	wantError(t, e, "已单独同步主干")
	if m.writes != 0 {
		t.Fatal("misleading draft published")
	}
	f.request.ReviewTarget = "main"
	_, e = f.review(s.workspace("lead"), s.task("2"))
	must(t, e)
	if m.writes != 0 {
		t.Fatal("plan published a draft")
	}
}
