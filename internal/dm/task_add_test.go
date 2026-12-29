package dm

import (
	"maps"
	"os"
	"strings"
	"testing"
)

func (s sandbox) emptyTask(id string) {
	s.t.Helper()
	s.bind("dev-"+id, id)
	s.ok("lead", "task create", Object{"id": id, "title": "网络选型 " + id, "requirements": "对比缓存命中耗时", "confirm": true})
}

func (s sandbox) addRequest(id, actor string, repos ...string) Object {
	s.t.Helper()
	rs := Object{}
	for _, rid := range repos {
		rs[rid] = Object{"branch": "feat/cache-" + id}
	}
	input := Object{"id": id, "revision": s.task(id).Rev, "repositories": rs, "reason": "调整缓存读写"}
	if actor == "lead" {
		input["owner"] = "dev-" + id
	}
	return s.confirmAdd(actor, input)
}

func (s sandbox) confirmAdd(actor string, input Object) Object {
	s.t.Helper()
	p := s.ok(actor, "task add", input)
	input["plan"], input["repositories"], input["confirm"] = p["plan"], p["repositories"], true
	for _, r := range p["repositories"].(Object) {
		r.(Object)["base_choice"] = "recommended"
	}
	return input
}

func TestUnifiedTaskScope(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api", "infra", "store")
	s.emptyTask("1")
	s.emptyTask("2")
	if len(s.task("1").Repos) != 0 || exists(s.file("worktrees/tasks/1")) {
		t.Fatal("created a checkout for analysis")
	}
	in := Object{"id": "1", "revision": s.task("1").Rev, "summary": "计划先看页面"}
	s.fail("dev-2", "task progress", in)
	s.ok("dev-1", "task progress", in)
	q := s.addRequest("1", "dev-1", "web")
	if exists(s.tree("1", "web")) {
		t.Fatal("preflight wrote a tree")
	}
	bad := maps.Clone(q)
	bad["reason"] = "改变授权范围"
	s.refused("dev-1", "task add", bad, "PLAN_CHANGED")
	s.ok("dev-1", "task add", q)
	s.fail("dev-1", "task add", q)
	tr := s.task("1")
	if tr.State != "developing" || len(tr.Repos) != 1 || tr.Repos["web"].Owner != "dev-1" || tr.Repos["web"].AddedFor != q["reason"] {
		t.Fatal(tr)
	}
	web := s.tree("1", "web")
	write(t, web+"/scratch", "unsaved change")
	gitTest(t, web, "add", "scratch")
	index := gitTest(t, web, "write-tree")
	s.ok("lead", "task add", s.addRequest("1", "lead", "api", "store"))
	tr = s.task("1")
	if len(tr.Repos) != 3 || tr.Addition != nil || tr.Summary != "计划先看页面" || exists(s.tree("1", "infra")) || content(t, web+"/scratch") != "unsaved change" || index != gitTest(t, web, "write-tree") {
		t.Fatal("scope or staged content changed", tr)
	}
	for _, id := range []string{"web", "api", "store"} {
		if gitTest(t, s.tree("1", id), "branch", "--show-current") != "feat/cache-1" || gitTest(t, s.file("repos/"+id), "branch", "--show-current") != "main" {
			t.Fatal(id)
		}
	}
	s.ok("dev-2", "task add", s.addRequest("2", "dev-2", "web"))
	if exists(s.tree("2", "web") + "/scratch") {
		t.Fatal("independent task saw unrelated edit")
	}
}

func TestAddPreflightGuards(t *testing.T) {
	s := lab(t)
	setupRepos(s, "api", "web")
	s.create("1", "web")
	s.emptyTask("2")
	in := Object{"id": "1", "revision": s.task("1").Rev, "reason": "要修改接口", "repositories": Object{"api": Object{"branch": "feat/one"}}}
	for _, bad := range []Object{
		{"id": "!"}, {"revision": 0}, {"reason": ""}, {"repositories": Object{}},
		{"owner": "dev-2"}, {"from_task": "1"}, {"repositories": Object{"web": Object{"branch": "feat/duplicate"}}},
		{"repositories": Object{"api": Object{"branch": "main"}}},
		{"repositories": Object{"api": Object{"branch": "feat/选项"}}},
		{"repositories": Object{"api": Object{"branch": "feat/one", "owner": "dev-2"}}},
	} {
		q := maps.Clone(in)
		maps.Copy(q, bad)
		s.fail("dev-1", "task add", q)
	}
	s.fail("dev-2", "task add", in)
	s.fail("lead", "task add", in)
	q := s.confirmAdd("dev-1", maps.Clone(in))
	write(t, s.tree("1", "api")+"/keep", "mine")
	s.fail("dev-1", "task add", q)
	if content(t, s.tree("1", "api")+"/keep") != "mine" {
		t.Fatal("overwrote target")
	}
	must(t, os.Rename(s.tree("1", "api"), s.file("saved")))
	repo := s.file("repos/api")
	changeCommit(t, repo, "base", "moved")
	s.refused("dev-1", "task add", q, "PLAN_CHANGED")
	if exists(s.tree("1", "api")) {
		t.Fatal("created stale baseline")
	}
	s.ok("dev-1", "task progress", Object{"id": "1", "revision": s.task("1").Rev, "state": "paused", "summary": "稍后继续"})
	in["revision"] = s.task("1").Rev
	s.fail("dev-1", "task add", in)
}

func TestAddRepairAndLegacyOwner(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.ok("lead", "session bind", Object{"session": Object{"id": "study", "role": "research", "task": "1"}, "confirm": true})
	s.ok("lead", "task create", Object{"id": "1", "title": "旧版调研", "research_topic": "跨端", "non_code": true, "confirm": true})
	input := s.addRequest("1", "study", "web")
	pre := s.workspace("lead")
	if pre.require("primary") != nil || s.workspace("study").require("research") != nil {
		t.Fatal("preflight switched role")
	}
	s.interrupt("study", "task add", input, sessionsFile, 1)
	if s.task("1").Addition == nil || exists(s.tree("1", "web")) {
		t.Fatal("missing durable add intent")
	}
	repair := Object{"id": "1", "confirm": true}
	s.fail("guest", "task repair", repair)
	s.ok("study", "task repair", repair)
	if s.workspace("study").dev("study", "1") != nil || s.task("1").ResearchTopic != "跨端" {
		t.Fatal("lost dedicated conversation or topic")
	}
	write(t, s.tree("1", "web")+"/user", "preserve")
	s.interrupt("study", "task add", s.addRequest("1", "study", "api"), "tasks/1/task.yaml", 2)
	if !exists(s.tree("1", "api")) || s.task("1").State != "creating" {
		t.Fatal("missing interrupted checkout")
	}
	s.bind("other", "1")
	s.fail("other", "task repair", repair)
	s.ok("lead", "task repair", repair)
	if content(t, s.tree("1", "web")+"/user") != "preserve" || s.task("1").Addition != nil {
		t.Fatal("repair affected existing checkout")
	}
}

func TestUnifiedTaskPrompts(t *testing.T) {
	for prompt, want := range map[string]string{
		"给这个任务创建一个分支": "task add", "当前任务加上后端": "task add",
		"给当前任务追加仓库 api": "task add", "把 web 仓库也加进来": "task add", "释放 web 工作树": "task park",
		"恢复工作树": "task resume", "从本任务移除 API 仓库": "task remove", "保存阶段成果": "task result ",
		"找一下之前的缓存实现": "task results", "吸收选型开发任务的成果": "task results", "参考任务 1001 的方案": "task results",
		"使用第二轮实验结果": "task results", "参考已完结任务": "task results", "基于产品选型创建任务选型提速": "from_task",
	} {
		h := taskPrompt(prompt)
		if !strings.Contains(h, want) || strings.Contains(h, "类型") || want == "task results" && strings.Contains(h, "from_task") {
			t.Errorf("%s => %s", prompt, h)
		}
	}
	s := lab(t)
	setupRepos(s, "web")
	s.emptyTask("1")
	if !strings.Contains(s.workspace("dev-1").lifecycle(lifecycleEvent{Event: "UserPromptSubmit", Prompt: "按方案实现", Turn: "turn"}), "task add") {
		t.Fatal("missing task-scoped implementation hint")
	}
}

func TestUnifiedAnalysisWithoutGit(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.emptyTask("1")
	w := s.workspace("dev-1")
	state := s.task("1")
	sess := session{Role: "development", Task: "1", ID: "dev-1"}
	if _, e := w.rotationScene(sess); e != nil {
		t.Fatal(e)
	}
	q := s.ok("dev-1", "issue route", nil)
	if len(q["candidates"].([]any)) != 1 {
		t.Fatal(q)
	}
	i := s.ok("lead", "issue put", Object{"id": "cache", "title": "选型", "expected": "优化查询"})
	s.ok("dev-1", "issue link", Object{"id": "cache", "task": "1", "revision": i["revision"], "task_revision": state.Rev, "confirm": true})
	write(t, s.file("artifacts/experiments/test/main.go"), "package main")
	dir, e := w.runDir(sess, runOptions{task: "1", cwd: "artifacts/experiments/test"})
	if e != nil || !samePath(dir, s.file("artifacts/experiments/test")) {
		t.Fatal(dir, e)
	}
	for _, bad := range []runOptions{{repo: "web"}, {cwd: "repos/web"}, {cwd: "worktrees"}, {task: "wrong"}, {cwd: "../other"}} {
		if _, e = w.runDir(sess, bad); e == nil {
			t.Fatal("unregistered task command", bad)
		}
	}
	s.ok("dev-1", "task progress", Object{"id": "1", "revision": s.task("1").Rev, "state": "developing", "summary": "比较缓存"})
	s.create("2", "web")
	choices, e := w.choices()
	must(t, e)
	if len(choices.Tasks) != 1 || choices.Tasks[0].ID != "2" {
		t.Fatal(choices.Tasks)
	}
	targets, e := w.resolveTargets(opsPlanArgs{Targets: []runTarget{{ID: "combo", Profile: "dev", Source: runSource{Kind: "all"}}}}, nil)
	must(t, e)
	if len(targets[0].Source.Items) != 1 || targets[0].Source.Items[0].Task != "2" {
		t.Fatal(targets)
	}
}

func TestAddOwnerAndScopeFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.emptyTask("1")
	s.create("2", "web")
	w := s.workspace("dev-1")
	legacy := s.task("1")
	legacy.Addition = &repoAddition{Actor: "dev-1", Repos: []string{"api"}}
	wantError(t, w.activateOwners(legacy), "负责人")
	brokenRecord(t, w, sessionsFile, func() error { return w.taskSession("1") })
	brokenRecord(t, w, sessionsFile, func() error { return w.activateOwners(legacy) })
	q := addRepoArgs{ID: "1", Revision: legacy.Rev, Reason: "接口调整", Repos: map[string]repoRequest{"api": {Branch: "feat/read"}}}
	brokenRecord(t, w, sessionsFile, func() error { _, e := addRepos(w, q); return e })
	p, e := addRepos(w, q)
	must(t, e)
	q.Plan, q.Confirm, q.Repos = p.(taskPlan).Plan, true, p.(taskPlan).Repos
	req := q.Repos["api"]
	req.BaseChoice = "recommended"
	q.Repos["api"] = req
	_, e = addRepos(rejectRecord(t, w, "tasks/1/task.yaml", 1), q)
	wantError(t, e, errInterrupted.Error())
	if exists(s.tree("1", "api")) || s.task("1").Addition != nil {
		t.Fatal("applied before persisting intent")
	}
	q.Parent = "2"
	q.Confirm = false
	_, e = addRepos(w, q)
	wantError(t, e, "from_task")
}

func TestAddLegacyInferredTopic(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.ok("lead", "session bind", Object{"session": Object{"id": "old", "role": "research", "task": "1"}, "confirm": true})
	s.ok("lead", "task create", Object{"id": "1", "title": "旧调研", "non_code": true, "confirm": true})
	s.ok("old", "research write", Object{"topic": "旧调研", "content": "先前对照组"})
	s.ok("old", "task add", s.addRequest("1", "old", "web"))
	if s.task("1").ResearchTopic != "旧调研" {
		t.Fatal("lost inferred topic after a legacy upgrade")
	}
}
