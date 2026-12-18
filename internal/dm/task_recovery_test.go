package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskCreationProcessExit(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.bind("writer", "31")
	input := s.confirmTask(Object{"title": "跨仓库标题", "repositories": Object{"api": Object{"branch": "feat/t"}, "web": Object{"branch": "feat/t"}}, "requirements": "标题同步"}, "31", "writer")
	originalPlan := input["plan"]
	record := "tasks/31/task.yaml"
	// An interruption at the initial intent must not lose or silently replace
	// the request, or create a branch before the repository plan is durable.
	s.interrupt("lead", "task create", input, record, 1)
	req := s.file(meta + "/tasks/31/requirements.md")
	original := content(t, req)
	if !strings.Contains(original, "标题同步") || exists(s.file(meta+"/"+record)) || exists(s.tree("31", "api")) {
		t.Fatal("request or intent boundary violated")
	}
	input["requirements"] = "other"
	s.refused("lead", "task create", input, "PLAN_CHANGED")
	input["plan"] = s.ok("lead", "task plan", Object{"title": input["title"], "repositories": input["repositories"], "requirements": "other"})["plan"]
	s.refused("lead", "task create", input, "内容不符")
	if content(t, req) != original {
		t.Fatal("overwrote request on retry")
	}
	input["requirements"], input["plan"] = "标题同步", originalPlan
	s.interrupt("lead", "task create", input, record, 2)
	if s.ok("lead", "task show", Object{"id": "31"})["state"] != "creating" {
		t.Fatal("missing creation intent")
	}
	for _, name := range []string{"web", "api"} {
		tree := s.tree("31", name)
		if gitTest(t, tree, "branch", "--show-current") != "feat/t" {
			t.Fatal("missing checkout")
		}
		write(t, filepath.Join(tree, "main.txt"), "user edit "+name)
	}
	args := Object{"id": "31", "confirm": true}
	s.fail("ops", "task repair", args)
	s.fail("lead", "task repair", Object{"id": "31"})
	s.fail("lead", "task repair", Object{"id": "missing", "confirm": true})
	s.fail("lead", "task handoff", Object{"id": "31", "confirm": true, "revision": s.task("31").Rev})
	s.ok("lead", "task repair", args)
	s.refused("lead", "task repair", args, "创建中断")
	s.refused("lead", "task create", input, "已存在")
	sel, e := s.workspace("lead").selected()
	must(t, e)
	if len(sel.Tasks) != 1 || s.task("31").State != "developing" {
		t.Fatal("duplicate registration")
	}
	for _, name := range []string{"web", "api"} {
		repo := s.file("repos/" + name)
		if content(t, filepath.Join(s.tree("31", name), "main.txt")) != "user edit "+name || gitTest(t, repo, "branch", "--show-current") != "main" || strings.Count(gitTest(t, repo, "worktree", "list", "--porcelain"), "worktree ") != 2 {
			t.Fatal("repair recreated a tree or lost changes", name)
		}
	}
}

func TestTaskPartialWorktreeRepair(t *testing.T) {
	s := lab(t)
	setupRepos(s, "a", "b")
	s.bind("dev", "1")
	w := s.workspace("lead")
	in := createTaskArgs{ID: "1", Owner: "dev", Confirm: true, Title: "修复", Repos: map[string]repoRequest{"a": {Branch: "feat/1", Base: "main", BaseChoice: "recommended"}, "b": {Branch: "feat/1", Base: "main", BaseChoice: "recommended"}}}
	_, plan, err := w.prepareTask(in, false)
	must(t, err)
	in.Plan = plan.Plan
	_, e := createTask(rejectGit(t, w, 2, "worktree", "add"), in)
	wantError(t, e, errInterrupted.Error())
	first, second := "a", "b"
	if !exists(s.tree("1", first)) {
		first, second = second, first
	}
	tree := s.tree("1", first)
	if !exists(tree) || exists(s.tree("1", second)) {
		t.Fatal("expected partial worktree creation")
	}
	write(t, filepath.Join(tree, "notes.md"), "local notes")
	item := s.task("1")
	if item.State != "creating" {
		t.Fatal("lost partial task")
	}
	subset := item
	subset.Repos = map[string]*taskRepo{first: item.Repos[first]}
	brokenRecord(t, w, "repositories.yaml", func() error { _, e := w.createTrees(subset); return e })
	_, e = rejectRecord(t, w, selectionFile, 1).createTrees(item)
	wantError(t, e, errInterrupted.Error())
	if s.task("1").State != "creating" || content(t, filepath.Join(tree, "notes.md")) != "local notes" {
		t.Fatal("repair ignored selection failure")
	}
	s.ok("lead", "task repair", Object{"id": "1", "confirm": true})
	if content(t, filepath.Join(tree, "notes.md")) != "local notes" || !exists(s.tree("1", second)) {
		t.Fatal("incomplete repair")
	}
}

func TestExperimentCreationProcessExit(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.bind("dev", "1")
	s.bind("second", "1")
	w := s.workspace("dev")
	a := experimentArgs{ID: "try", Repo: "web", Confirm: true}
	_, e := experimentCreate(s.workspace("lead"), a)
	wantError(t, e, "")
	for _, bad := range []experimentArgs{{}, {ID: "../bad", Repo: "web", Confirm: true}, {ID: "test", Repo: "absent", Confirm: true}, {ID: "test", Repo: "web", Base: "unknown", Confirm: true}} {
		_, e = experimentCreate(w, bad)
		wantError(t, e, "")
	}
	file := "local/experiments/try/web.yaml"
	path := s.file("worktrees/experiments/try/web")
	brokenRecord(t, w, file, func() error { _, e := experimentCreate(w, a); return e })
	write(t, path, "owned")
	_, e = experimentCreate(w, a)
	wantError(t, e, "已被占用")
	if content(t, path) != "owned" {
		t.Fatal("touched unrelated path")
	}
	must(t, os.Remove(path))
	_, e = experimentCreate(rejectRecord(t, w, file, 1), a)
	wantError(t, e, errInterrupted.Error())
	_, e = experimentCreate(rejectGit(t, w, 1, "worktree", "add"), a)
	wantError(t, e, errInterrupted.Error())
	s.interrupt("dev", "experiment create", Object{"id": "try", "repo": "web", "confirm": true}, file, 2)
	head := gitTest(t, path, "rev-parse", "HEAD")
	_, e = experimentCreate(s.workspace("second"), a)
	wantError(t, e, "已使用")
	gitTest(t, path, "switch", "-c", "unrelated")
	_, e = experimentCreate(w, a)
	wantError(t, e, "登记不符")
	gitTest(t, path, "switch", "--detach")
	changeCommit(t, path, "experiment.txt", "independent")
	_, e = experimentCreate(w, a)
	wantError(t, e, "基线已变化")
	if content(t, filepath.Join(path, "experiment.txt")) != "independent" {
		t.Fatal("lost independent work")
	}
	gitTest(t, path, "branch", "keep-detached", "HEAD")
	gitTest(t, path, "switch", "--detach", head)
	write(t, filepath.Join(path, "notes.md"), "my findings")
	_, e = experimentCreate(w, a)
	must(t, e)
	_, e = experimentCreate(w, a)
	wantError(t, e, "已使用")
	if content(t, filepath.Join(path, "notes.md")) != "my findings" || gitTest(t, path, "show", "keep-detached:experiment.txt") != "independent" {
		t.Fatal("overwrote experiment")
	}
}
