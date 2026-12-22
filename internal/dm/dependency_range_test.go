package dm

import (
	"path/filepath"
	"testing"
)

func TestDerivedUnrecordedMerge(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	first := changeCommit(t, a, "selection", "v1")
	s.publish("1")
	s.derive("1", "2", "pushed")
	changeCommit(t, b, "speed", "fast")
	latest := changeCommit(t, a, "feedback", "private")
	gitTest(t, b, "merge", "--no-edit", "feat/1")
	push := Object{"id": "2", "repo": "web", "account": "mock"}
	s.refused("dev-2", "git push", push, "未登记的父任务增量")
	s.ok("dev-2", "git sync", Object{"id": "2", "repo": "web", "base_id": latest, "confirm": true, "parent_version": "local"})
	if s.ok("dev-2", "git push", push)["inherited_commits"] == nil {
		t.Fatal("implicit scope expansion")
	}
	gitTest(t, repo, "merge", "--squash", "feat/1")
	gitTest(t, repo, "commit", "-qm", "land A")
	base := gitTest(t, repo, "rev-parse", "HEAD")
	s.publish("1")
	s.receiptFor("1", latest, "main", "merged", base)
	sync := Object{"id": "2", "repo": "web", "confirm": true, "strategy": "rebase", "base_id": base, "replay_from": latest}
	s.refused("dev-2", "git sync", sync, "合并提交")
	sync["strategy"] = "merge"
	s.ok("dev-2", "git sync", sync)
	if content(t, filepath.Join(b, "feedback")) != "private" || gitTest(t, b, "diff", "--name-only", "main...HEAD") != "speed" {
		t.Fatal("unexpected merge contents")
	}
	if s.task("2").Repos["web"].Start != first {
		t.Fatal("wrong initial boundary")
	}
}

func TestDerivedCrossRepoAndIssueRetry(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1", "web")
	parent := changeCommit(t, s.tree("1", "web"), "selection", "v1")
	s.ok("lead", "issue put", Object{"id": "slow", "title": "选型速度慢", "actual": "等待"})
	input := deriveInput("1", "2", "local")
	input["repositories"].(Object)["api"] = Object{"branch": "perf/selection-api"}
	input["issues"] = []string{"slow"}
	s.bind("dev-2", "2")
	req := s.confirmTask(input, "2", "dev-2")
	s.interrupt("lead", "task create", req, "tasks/2/task.yaml", 2)
	s.fail("lead", "task create", req)
	s.ok("lead", "task repair", Object{"id": "2", "confirm": true})
	b := s.task("2")
	if len(b.Issues) != 1 || b.Repos["web"].Start != parent || b.Repos["api"].Origin != nil || b.Repos["api"].Start != gitTest(t, s.file("repos/api"), "rev-parse", "main") {
		t.Fatal(b)
	}
	if issue := s.ok("lead", "issue show", Object{"id": "slow"}); len(issue["tasks"].([]any)) != 1 {
		t.Fatal(issue)
	}
	b.Repos["web"].Origin.Tip = "broken"
	must(t, b.save(s.workspace("lead")))
	s.refused("lead", "task show", Object{"id": "2"}, "派生任务来源")
}
