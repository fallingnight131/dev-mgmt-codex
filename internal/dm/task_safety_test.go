package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTaskIntentValidation(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	good := createTaskArgs{ID: "1", Title: "report", NonCode: true, Confirm: true}
	_, e := createTask(s.workspace("ops"), good)
	wantError(t, e, "")
	for _, edit := range []func(*createTaskArgs){
		func(a *createTaskArgs) { a.Confirm = false },
		func(a *createTaskArgs) { a.ID = "../bad" },
		func(a *createTaskArgs) { a.Requirements = sampleAssignment + "dummy-input" },
		func(a *createTaskArgs) { a.Title = " " },
		func(a *createTaskArgs) { a.Plan = "unrelated-plan" },
		func(a *createTaskArgs) { a.Repos = map[string]repoRequest{"web": {Branch: "feat/report"}} },
		func(a *createTaskArgs) { a.Issues = []string{"unknown"} },
		func(a *createTaskArgs) { a.Depends = []string{"missing"} },
		func(a *createTaskArgs) {
			a.NonCode = false
			a.Repos = map[string]repoRequest{"missing": {Branch: "feature"}}
		},
	} {
		in := good
		edit(&in)
		_, e = createTask(w, in)
		wantError(t, e, "")
		if exists(s.file(meta + "/tasks/1/task.yaml")) {
			t.Fatal("invalid request created task")
		}
	}
	_, e = createTask(rejectRecord(t, w, "tasks/1/task.yaml", 1), good)
	wantError(t, e, errInterrupted.Error())
	_, e = createTask(rejectRecord(t, w, "tasks/1/task.yaml", 2), good)
	wantError(t, e, errInterrupted.Error())
	if s.task("1").State != "creating" {
		t.Fatal("incorrect non-code task state")
	}
	s.ok("lead", "task repair", Object{"id": "1", "confirm": true})
	if s.task("1").State != "pending" {
		t.Fatal("non-code task resumed incorrectly")
	}
	invalid := task{ID: "wrong", Rev: 1}
	must(t, w.save("tasks/2/task.yaml", invalid))
	_, e = w.task("2")
	wantError(t, e, "ID")
	invalid.ID = "2"
	invalid.Repos = map[string]*taskRepo{"web": nil}
	must(t, w.save("tasks/2/task.yaml", invalid))
	_, e = w.tasks()
	wantError(t, e, "损坏")
	base := s.file(meta + "/tasks")
	occupied := filepath.Join(base, "4", "requirements.md")
	must(t, os.MkdirAll(occupied, 0700))
	good.ID = "4"
	_, e = createTask(w, good)
	wantError(t, e, "非普通文件")
	if exists(filepath.Join(base, "4", "task.yaml")) {
		t.Fatal("intent missing its request")
	}
	good.ID = "5"
	elsewhere := t.TempDir()
	linkDir(t, elsewhere, filepath.Join(base, "5"))
	_, e = createTask(w, good)
	wantError(t, e, "链接")
	good.ID = "6"
	linkDir(t, elsewhere, filepath.Join(base, "6", "requirements.md"))
	_, e = createTask(w, good)
	wantError(t, e, "链接")
	must(t, os.Rename(base, s.file("saved-tasks")))
	_, e = w.tasks()
	wantError(t, e, "")
	linkDir(t, elsewhere, base)
	_, e = w.tasks()
	wantError(t, e, "链接")
	files, e := os.ReadDir(elsewhere)
	must(t, e)
	if len(files) != 0 {
		t.Fatal("wrote outside workspace")
	}
}

func TestBranchPreparationBoundaries(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.bind("writer", "1")
	w := s.workspace("lead")
	item := task{ID: "1"}
	valid := repoRequest{Owner: "writer", Branch: "feat/work"}
	repo := s.file("repos/web")
	personal := "local/test"
	var e error
	for _, id := range []string{"../bad", "unknown"} {
		_, e = w.prepareRepo(item, id, valid, false)
		wantError(t, e, "")
	}
	brokenRecord(t, w, "repositories.yaml", func() error { _, e := w.prepareRepo(item, "web", valid, false); return e })
	brokenRecord(t, w, sessionsFile, func() error { _, e := w.prepareRepo(item, "web", valid, false); return e })
	gitTest(t, repo, "branch", "taken")
	for _, tt := range []struct{ branch, base, target, owner, why string }{
		{"", "", "", "", "任务分支名"},
		{"HEAD", "", "", "", "无效分支名"},
		{"main", "", "", "", "主分支"},
		{personal, "", "", "", "个人主干"},
		{"feature", personal, "", "", "个人主干"},
		{"feature", "release", "", "", "明确目标"},
		{"feature", "", "", "other", "绑定任务"},
		{"feature", "missing", "main", "writer", "缺少本地基线"},
		{"taken", "", "", "writer", "已存在"},
		{"feature", "", "feature", "writer", "重名"},
		{"feature", "", "HEAD", "writer", "无效分支名"},
	} {
		_, e = w.prepareRepo(item, "web", repoRequest{Branch: tt.branch, Base: tt.base, Target: tt.target, Owner: tt.owner}, false)
		wantError(t, e, tt.why)
	}
	for _, cmd := range [][]string{{"rev-parse", "--show-toplevel"}, {"rev-parse", "--absolute-git-dir"}, {"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/feat/work^{commit}"}} {
		_, e = rejectGit(t, w, 1, cmd...).prepareRepo(item, "web", valid, false)
		wantError(t, e, "")
	}
	item.Depends = []string{"missing"}
	_, e = w.prepareRepo(item, "web", valid, false)
	wantError(t, e, "")
	item.Depends = nil
	c, e := w.catalog()
	must(t, e)
	r := c.Repos["web"]
	r.Delivery.Source = "HEAD"
	c.Repos["web"] = r
	must(t, w.save("repositories.yaml", c))
	_, e = w.prepareRepo(item, "web", valid, false)
	wantError(t, e, "无效分支名")
	r.Delivery.Source = ""
	r.Delivery.PushRemote = "does-not-exist"
	c.Repos["web"] = r
	must(t, w.save("repositories.yaml", c))
	_, e = w.prepareRepo(item, "web", valid, false)
	wantError(t, e, "")
	path := s.tree("1", "web")
	write(t, path, "owned")
	_, e = w.prepareRepo(item, "web", valid, false)
	wantError(t, e, "已存在")
	if content(t, path) != "owned" {
		t.Fatal("overwrote existing worktree target")
	}
	must(t, os.Remove(path))
	linkDir(t, t.TempDir(), path)
	_, e = w.prepareRepo(item, "web", valid, false)
	wantError(t, e, "链接")
	if gitTest(t, repo, "branch", "--show-current") != "main" || gitTest(t, repo, "branch", "--list", "feat/work") != "" {
		t.Fatal("preflight changed branches")
	}
}

func TestWorktreeOwnership(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.bind("replacement", "1")
	w, dev := s.workspace("lead"), s.workspace("dev-1")
	item := s.task("1")
	dir := s.tree("1", "web")
	original := s.file("repos/web")
	s.fail("dev-1", "task attached", Object{"id": "missing"})
	for _, path := range []string{original, "worktrees/tasks/1/web", dir} {
		s.refused("dev-1", "task attached", Object{"id": "1", "repo": "web", "path": path, "managed": path == dir}, "非托管")
	}
	_, e := w.checkout(item, "web", true)
	wantError(t, e, "WRITER_MISMATCH")
	item.Repos["web"].Owner = "lead"
	_, e = w.checkout(item, "web", true)
	wantError(t, e, "职责")
	item.Repos["web"].Owner = dev.Actor
	item.State = "pending"
	_, e = dev.checkout(item, "web", true)
	wantError(t, e, "不可写")
	tr := item.Repos["web"]
	tr.Parked = "temp"
	_, e = w.checkout(item, "web", false)
	wantError(t, e, "暂时释放")
	tr.Parked = ""
	saved := tr.Worktree
	tr.Worktree = "repos/web"
	_, e = w.checkout(item, "web", false)
	wantError(t, e, "不匹配")
	_, e = w.createTrees(item)
	wantError(t, e, "不匹配")
	tr.Worktree = saved
	for _, tc := range []struct {
		nth  int
		args []string
	}{
		{1, []string{"rev-parse", "--path-format=absolute"}},
		{2, []string{"rev-parse", "--path-format=absolute"}},
		{1, []string{"symbolic-ref", "-q"}},
	} {
		g := rejectGit(t, w, tc.nth, tc.args...).git(original)
		_, e = linked(dir, g, tr.Branch)
		wantError(t, e, errInterrupted.Error())
	}
	item.State = "creating"
	item.Issues = []string{"undeclared"}
	_, e = w.createTrees(item)
	wantError(t, e, "")
	item.Issues = nil
	tr.Start = "unrelated"
	_, e = w.createTrees(item)
	wantError(t, e, "预期基线")
	tr.Branch = "HEAD"
	_, e = w.createTrees(item)
	wantError(t, e, "无效分支名")
	tr.Branch = "another"
	_, e = w.createTrees(item)
	wantError(t, e, "登记不符")
	_, e = rejectGit(t, w, 1, "rev-parse", "--show-toplevel").createTrees(item)
	wantError(t, e, errInterrupted.Error())
	_, e = w.createTrees(task{ID: "1", Repos: map[string]*taskRepo{"unknown": {}}})
	wantError(t, e, "移出清单")
	hand := handoffArgs{ID: "1", Confirm: true, Revision: item.Rev, Owners: map[string]string{"web": "replacement"}}
	_, e = handoffTask(dev, hand)
	wantError(t, e, "职责")
	for _, a := range []handoffArgs{{}, {ID: "unknown", Confirm: true}, {ID: "1", Confirm: true, Revision: item.Rev, Owners: map[string]string{"web": "invalid"}}, {ID: "1", Confirm: true, Revision: item.Rev, Owners: map[string]string{"other": "replacement"}}} {
		_, e = handoffTask(w, a)
		wantError(t, e, "")
	}
	_, e = handoffTask(rejectGit(t, w, 1, "rev-parse", "--absolute-git-dir"), hand)
	wantError(t, e, errInterrupted.Error())
	if s.task("1").Repos["web"].Owner != "dev-1" {
		t.Fatal("failed handoff changed writer")
	}
	item = s.task("1")
	item.Repos["web"].Owner = ""
	must(t, item.save(w))
	_, e = handoffTask(w, handoffArgs{ID: "1", Revision: item.Rev, Confirm: true})
	wantError(t, e, "未分配")
	linkDir(t, t.TempDir(), s.tree("other", "web"))
	item.ID = "other"
	item.Repos["web"].Worktree = "worktrees/tasks/other/web"
	_, e = w.checkout(item, "web", false)
	wantError(t, e, "链接")
	_, e = w.createTrees(item)
	wantError(t, e, "链接")
	if gitTest(t, original, "branch", "--show-current") != "main" {
		t.Fatal("primary branch changed")
	}
}
