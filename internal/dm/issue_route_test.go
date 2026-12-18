package dm

import (
	"slices"
	"testing"
)

func TestIssueRouting(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	ref := ticket{Platform: "gitlab", Project: "group/web", Number: "7", URL: "https://example.invalid/group/web/-/work_items/7"}
	for _, args := range []Object{nil, {"ticket": ref}} {
		found := s.ok("lead", "issue route", args)
		if found["issue"] != nil || len(found["candidates"].([]any)) != 1 || exists(s.file(meta+"/local/task-counter.yaml")) {
			t.Fatal("reading a new work item must not create state", found)
		}
	}
	before := s.task("1")
	in := Object{"id": "wi-7", "title": "产品选型", "expected": "同一页比较产品能力", "ticket": ref}
	s.ok("lead", "issue put", in)
	s.refused("lead", "issue put", Object{"id": "wi-7", "revision": 1, "title": "产品选型", "expected": "范围", "tasks": []string{"1"}}, "REQUIRES_CONFIRMATION")
	found := s.ok("dev-1", "issue route", Object{"ticket": ref})
	i := found["issue"].(Object)
	c := found["candidates"].([]any)[0].(Object)
	if i["id"] != in["id"] || i["expected"] != in["expected"] || c["id"] != "1" || c["linked"] != false || c["repositories"].(Object)["web"].(Object)["branch"] != "feat/1" {
		t.Fatal(found)
	}
	a := Object{"id": i["id"], "revision": i["revision"], "task": c["id"], "task_revision": c["revision"]}
	s.refused("lead", "issue link", a, "REQUIRES_CONFIRMATION")
	a["confirm"] = true
	s.fail("ops", "issue link", a)
	s.fail("lead", "issue link", Object{"task": "missing", "confirm": true})
	s.fail("lead", "issue link", Object{"id": "missing", "task": "1", "task_revision": c["revision"], "confirm": true})
	a["revision"] = 0
	s.refused("lead", "issue link", a, "STALE_REVISION")
	a["revision"] = i["revision"]
	if s.task("1").Rev != before.Rev || s.ok("lead", "issue show", Object{"id": "wi-7"})["revision"] != i["revision"] {
		t.Fatal("unapproved choice changed the item or task")
	}
	s.ok("dev-1", "task progress", Object{"id": "1", "revision": before.Rev, "state": "ready", "summary": "等待验收"})
	s.refused("lead", "issue link", a, "STALE_REVISION")
	a["task_revision"] = s.task("1").Rev
	linked := s.ok("dev-1", "issue link", a)
	after := s.task("1")
	if !slices.Equal(after.Issues, []string{"wi-7"}) || after.State != "ready" || after.Repos["web"].Worktree != before.Repos["web"].Worktree || linked["ticket"].(Object)["url"] != ref.URL || linked["expected"] != in["expected"] || linked["tasks"].([]any)[0] != "1" {
		t.Fatal(after, linked)
	}
	a["revision"], a["task_revision"] = linked["revision"], after.Rev
	replayed := s.ok("lead", "issue link", a)
	if replayed["revision"] != linked["revision"] || s.task("1").Rev != after.Rev {
		t.Fatal("duplicate receipt changed versions")
	}
	s.refused("lead", "issue put", Object{"id": "wi-7", "title": "产品选型", "expected": "目标", "revision": linked["revision"], "tasks": []string{"1", "1"}}, "重复")
	other := ref
	other.Number = "9"
	s.refused("lead", "issue put", Object{"id": "wi-7", "title": "产品选型", "expected": "目标", "revision": linked["revision"], "ticket": other}, "来源")
	found = s.ok("lead", "issue route", Object{"id": "wi-7"})
	if found["candidates"].([]any)[0].(Object)["linked"] != true {
		t.Fatal("missing previous match")
	}
	// A stale choice cannot revive a task even with a newly read revision.
	after.State = "closing"
	must(t, after.save(w))
	s.refused("lead", "issue link", a, "STALE_REVISION")
	for _, state := range []string{"closing", "closed", "creating", "unknown"} {
		after.State = state
		must(t, after.save(w))
		a["task_revision"] = after.Rev
		s.refused("lead", "issue link", a, "未完结")
		if len(s.ok("lead", "issue route", Object{"ticket": ref})["candidates"].([]any)) != 0 {
			t.Fatal("offered ineligible task", state)
		}
	}
	after.State = "paused"
	after.Repos["web"].Retired = true
	if canRoute(after) || canRoute(task{State: "pending"}) {
		t.Fatal("task without a branch should not be offered for coding")
	}
	if gitTest(t, s.file("repos/web"), "for-each-ref", "--format=%(refname)", "refs/heads/feat") != "refs/heads/feat/1" {
		t.Fatal("routing created a branch")
	}
}

func TestIssueStartsNewTaskOnlyAfterChoice(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	src := Object{"id": "bug-11", "title": "产品不能对比", "actual": "第二个产品不可选"}
	s.ok("lead", "issue put", src)
	s.refused("lead", "task plan", Object{"title": "选型", "issues": []string{"bug-11", "bug-11"}, "repositories": productProposal()["repositories"]}, "重复")
	draft := productProposal()
	draft["issues"] = []string{"bug-11"}
	draft["repositories"].(Object)["web"].(Object)["branch"] = "fix/product-comparison"
	a := s.confirmTask(draft, "2", "worker")
	s.bind("worker", "2")
	src["revision"], src["expected"] = 1, "允许多选"
	s.ok("lead", "issue put", src)
	s.refused("lead", "task create", a, "PLAN_CHANGED")
	if exists(s.tree("2", "web")) || len(s.task("1").Issues) != 0 {
		t.Fatal("changed issue was assigned")
	}
	p := s.ok("lead", "task plan", Object{"title": a["title"], "requirements": a["requirements"], "issues": a["issues"], "repositories": a["repositories"]})
	a["plan"] = p["plan"]
	s.ok("lead", "task create", a)
	i, err := s.workspace("lead").issue("bug-11")
	must(t, err)
	if !slices.Equal(i.Tasks, []string{"2"}) || !slices.Equal(s.task("2").Issues, []string{i.ID}) || len(s.task("1").Issues) != 0 || s.task("2").Repos["web"].Branch != "fix/product-comparison" {
		t.Fatal("new task lost its source or changed another task")
	}
}

func TestIssueRouteRejectsAmbiguity(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	ref := ticket{Platform: "github", Project: "example/web", Number: "7", URL: "https://example.invalid/web/issues/7"}
	s.fail("visitor", "issue route", nil)
	s.fail("lead", "issue route", Object{"id": "missing"})
	s.fail("lead", "issue route", Object{"id": "wrong", "ticket": ref})
	s.fail("lead", "issue route", Object{"ticket": Object{"platform": "github", "number": "7"}})
	s.ok("lead", "issue put", Object{"id": "bug", "title": "问题", "actual": "页面异常", "ticket": ref})
	other := ref
	other.URL = "https://different.invalid/web/issues/7"
	s.refused("lead", "issue route", Object{"ticket": other}, "歧义")
	other.Project = "example/other"
	if s.ok("lead", "issue route", Object{"ticket": other})["issue"] != nil {
		t.Fatal("confused different projects")
	}
	brokenRecord(t, w, "issues/bug/issue.yaml", func() error { _, e := routeIssue(w, routeArgs{Ticket: &ref}); return e })
	r := task{ID: "test", State: "paused", Repos: map[string]*taskRepo{"web": {Branch: "fix/one"}, "old": {Retired: true}}}
	must(t, r.save(w))
	brokenRecord(t, w, "tasks/test/task.yaml", func() error { _, e := routeIssue(w, routeArgs{}); return e })
	c := s.ok("lead", "issue route", nil)["candidates"].([]any)[0].(Object)
	if c["state"] != "paused" || c["repositories"].(Object)["old"] != nil {
		t.Fatal(c)
	}
}
