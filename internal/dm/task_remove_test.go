package dm

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"
)

func (s sandbox) treeRequest(id, repo string) Object {
	return Object{"id": id, "repo": repo, "revision": s.task(id).Rev}
}

func (s sandbox) removeRequest(id, repo string, drop bool) Object {
	s.t.Helper()
	in := s.treeRequest(id, repo)
	in["delete_branch"] = drop
	pre := s.ok("lead", "task remove", in)
	in["plan"], in["idle"], in["confirm"] = pre["plan"], true, true
	return in
}

func (s sandbox) parkRequest(id, repo string) Object {
	s.t.Helper()
	in := s.treeRequest(id, repo)
	pre := s.ok("dev-"+id, "task park", in)
	in["plan"], in["head"], in["idle"], in["confirm"] = pre["plan"], pre["head"], true, true
	return in
}

func TestActiveRepoReleaseAndRemoval(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1", "web", "api")
	api, web := s.tree("1", "api"), s.tree("1", "web")
	s.ok("dev-1", "task attached", Object{"id": "1", "repo": "web", "path": web, "managed": false})
	write(t, api+"/mine", "keep")
	in := s.parkRequest("1", "web")
	s.fail("dev-1", "task park", in)
	in["detached"] = true
	s.ok("dev-1", "task park", in)
	task := s.task("1")
	if task.State != "developing" || exists(web) || task.Repos["web"].Parked != in["head"] || task.Repos["web"].Attached {
		t.Fatal("scope of release", task)
	}
	w := s.workspace("dev-1")
	_, e := w.checkout(task, "api", true)
	must(t, e)
	_, e = w.checkout(task, "web", true)
	wantError(t, e, "task resume")
	s.ok("dev-1", "task progress", Object{"id": "1", "revision": task.Rev, "summary": "继续接口", "state": "developing"})
	in = s.treeRequest("1", "web")
	in["confirm"] = true
	s.ok("dev-1", "task resume", in)
	if gitTest(t, web, "rev-parse", "HEAD") != task.Repos["web"].Parked {
		t.Fatal("wrong source on resume")
	}
	head := changeCommit(t, web, "new", "local only")
	del := s.treeRequest("1", "web")
	del["delete_branch"] = true
	s.refused("lead", "task remove", del, "未核实推送")
	drop := s.removeRequest("1", "web", false)
	bad := maps.Clone(drop)
	bad["plan"] = "changed"
	s.refused("dev-1", "task remove", bad, "PLAN_CHANGED")
	s.ok("dev-1", "task remove", drop)
	task = s.task("1")
	if exists(web) || len(task.Repos) != 1 || len(task.Removed) != 1 || task.Removed[0].Head != head || task.Removed[0].Deleted ||
		task.Removed[0].Record.Owner != "dev-1" || gitTest(t, s.file("repos/web"), "rev-parse", "feat/1") != head || content(t, api+"/mine") != "keep" {
		t.Fatal(task)
	}
	s.ok("dev-1", "task add", s.addRequest("1", "dev-1", "web"))
	if s.task("1").Repos["web"].Branch != "feat/cache-1" || gitTest(t, s.file("repos/web"), "rev-parse", "feat/1") != head {
		t.Fatal("overwrote a preserved branch")
	}
}

func TestRemoveLastRepoAndReenter(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.ok("dev-1", "task park", s.parkRequest("1", "web"))
	in := s.removeRequest("1", "web", true)
	bad := maps.Clone(in)
	bad["delete_branch"] = false
	s.fail("dev-1", "task remove", bad)
	s.ok("lead", "task remove", in)
	task := s.task("1")
	repo := s.file("repos/web")
	if len(task.Repos) != 0 || !task.Removed[0].Deleted || task.State == "closed" || gitTest(t, repo, "branch", "--list", "feat/1") != "" || gitTest(t, repo, "branch", "--show-current") != "main" {
		t.Fatal(task)
	}
	s.ok("dev-1", "task progress", Object{"id": "1", "revision": task.Rev, "summary": "回到分析阶段"})
	s.ok("dev-1", "task add", s.addRequest("1", "dev-1", "web"))
	task = s.task("1")
	if len(task.Removed) != 1 || len(task.Repos) != 1 {
		t.Fatal(task)
	}
}

func TestRemoveGuardedResources(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.bind("dev-2", "2")
	w := s.workspace("lead")
	in := s.treeRequest("1", "web")
	s.fail("lead", "task remove", Object{"id": "2"})
	s.fail("dev-2", "task remove", in)
	s.fail("lead", "task remove", Object{"id": "1", "repo": "web", "revision": 200})
	s.fail("lead", "task remove", Object{"id": "1", "repo": "api"})
	file := s.tree("1", "web") + "/local.ignored"
	write(t, file, "important")
	s.fail("dev-1", "task remove", in)
	if content(t, file) != "important" {
		t.Fatal("discarded ignored data")
	}
	must(t, os.Rename(file, s.file("mine")))
	must(t, w.save(acceptanceFile, acceptance{Queue: []queued{{Request: request{Task: "1", ID: "waiting"}}}}))
	s.refused("lead", "task remove", in, "验收")
	s.refused("dev-1", "task park", in, "验收")
	must(t, w.save(acceptanceFile, acceptance{}))
	item := s.task("1")
	r := item.Repos["web"]
	r.PendingSync = &syncCheckpoint{}
	must(t, item.save(w))
	s.fail("lead", "task remove", s.treeRequest("1", "web"))
	r.PendingSync = nil
	r.Pushed = r.Start
	must(t, item.save(w))
	in = s.treeRequest("1", "web")
	in["delete_branch"] = true
	s.refused("lead", "task remove", in, "保留分支")
	r.Pushed = ""
	r.Attached = true
	must(t, item.save(w))
	q := s.removeRequest("1", "web", true)
	s.fail("dev-1", "task remove", q)
	q["detached"] = true
	write(t, s.tree("1", "web")+"/last-minute", "outside")
	s.fail("lead", "task remove", q)
	if !exists(s.tree("1", "web") + "/last-minute") {
		t.Fatal("deleted after the plan changed")
	}
}

func TestRemoveInterrupted(t *testing.T) {
	for _, drop := range []bool{false, true} {
		name := "keep"
		if drop {
			name = "delete"
		}
		t.Run(name, func(t *testing.T) {
			s := lab(t)
			setupRepos(s, "web")
			s.create("1", "web")
			in := s.removeRequest("1", "web", drop)
			s.interrupt("lead", "task remove", in, "tasks/1/task.yaml", 1)
			if exists(s.tree("1", "web")) || s.task("1").Repos["web"] == nil {
				t.Fatal("wrong crash point")
			}
			if pre := s.ok("lead", "task remove", s.treeRequest("1", "web")); pre["plan"] != in["plan"] {
				t.Fatal("lost confirmation")
			}
			s.ok("lead", "task remove", in)
			if tr := s.task("1"); len(tr.Removed) != 1 || tr.Removed[0].Deleted != drop {
				t.Fatal(tr)
			}
		})
	}
}

func TestRemoveRefusalAndRecovery(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	q := s.removeRequest("1", "web", true)
	var in removeArgs
	b, _ := json.Marshal(q)
	must(t, json.Unmarshal(b, &in))
	_, err := removeRepo(rejectRecord(t, w, "/removals/", 1), in)
	wantError(t, err, errInterrupted.Error())
	_, err = removeRepo(rejectGit(t, w, 1, "worktree", "remove"), in)
	wantError(t, err, "")
	if !exists(s.tree("1", "web")) {
		t.Fatal("removed before journal or despite Git failure")
	}
	_, err = removeRepo(rejectGit(t, w, 1, "update-ref", "-d"), in)
	wantError(t, err, "")
	repo := s.file("repos/web")
	if exists(s.tree("1", "web")) || gitTest(t, repo, "branch", "--list", "feat/1") == "" {
		t.Fatal("lost branch")
	}
	other := s.file("outside")
	gitTest(t, repo, "worktree", "add", other, "feat/1")
	s.refused("lead", "task remove", q, "占用")
	gitTest(t, repo, "worktree", "remove", other)
	s.ok("lead", "task remove", q)
}

func TestRemoveAfterBranchDrift(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	in := s.removeRequest("1", "web", false)
	s.interrupt("lead", "task remove", in, "tasks/1/task.yaml", 1)
	repo := s.file("repos/web")
	newHead := changeCommit(t, repo, "external", "new tip")
	gitTest(t, repo, "branch", "-f", "feat/1", newHead)
	s.refused("lead", "task remove", in, "移除记录")
	if !strings.Contains(gitTest(t, repo, "rev-parse", "feat/1"), newHead) {
		t.Fatal("moved user ref")
	}
}

func TestLateDerivedRepository(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1", "web")
	tip := changeCommit(t, s.tree("1", "web"), "selection", "parent")
	s.create("2", "api")
	q := Object{"id": "2", "revision": s.task("2").Rev, "from_task": "1", "reason": "复用选型代码", "repositories": Object{"web": Object{"branch": "perf/selection", "from_version": "local"}}}
	s.ok("dev-2", "task add", s.confirmAdd("dev-2", q))
	child := s.task("2")
	if child.Parent != "1" || child.Repos["web"].Start != tip || child.Repos["api"].Origin != nil {
		t.Fatal(child)
	}
	s.refused("lead", "task remove", s.treeRequest("1", "web"), "任务 2")
	s.fail("dev-1", "task add", Object{"id": "1", "revision": s.task("1").Rev, "from_task": "2", "reason": "循环", "repositories": Object{"api": Object{"branch": "feat/a"}}})
	s.ok("dev-2", "task remove", s.removeRequest("2", "web", false))
	if s.task("2").Parent != "" || s.task("2").Removed[0].Record.Origin.Task != "1" {
		t.Fatal("lost provenance or kept stale dependency")
	}
	s.ok("lead", "task remove", s.removeRequest("1", "web", false))
}

func TestRemoveCorruptAndOccupied(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	task := s.task("1")
	in := removeArgs{ID: "1", Repo: "web", Revision: task.Rev}
	for _, file := range []string{"repositories.yaml", "tasks/other/task.yaml"} {
		brokenRecord(t, w, file, func() error { _, e := removeRepo(w, in); return e })
	}
	_, e := removeRepo(rejectGit(t, w, 1, "rev-parse", "--quiet"), in)
	wantError(t, e, "")
	_, g, e := rejectGit(t, w, 1, "worktree", "list").repo("web")
	must(t, e)
	wantError(t, removeLocalRef(g, "feat/1", task.Repos["web"].Start), "")
	if !exists(s.tree("1", "web")) {
		t.Fatal("lost worktree after Git failure")
	}
	r := task.Repos["web"]
	r.Worktree = "worktrees/tasks/1/wrong"
	must(t, task.save(w))
	s.refused("lead", "task remove", s.treeRequest("1", "web"), "路径")
	r.Worktree = "worktrees/tasks/1/web"
	r.Parked = r.Start
	must(t, task.save(w))
	s.refused("lead", "task remove", s.treeRequest("1", "web"), "占用")
}
