package dm

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func productProposal() Object {
	return Object{"title": "产品选型", "requirements": "按产品能力对比候选项", "repositories": Object{"web": Object{"branch": "feat/product-selection"}}}
}

func TestTaskPlanConfirmation(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	web := s.file("repos/web")
	api := s.file("repos/api")
	before := gitTest(t, web, "rev-parse", "main")
	w := s.workspace("lead")
	a := productProposal()
	a["repositories"].(Object)["api"] = Object{"branch": "feat/product-selection"}
	s.fail("unbound", "task plan", a)
	s.fail("lead", "task plan", nil)
	s.fail("lead", "task plan", Object{"title": sampleAssignment + "test-placeholder", "repositories": a["repositories"]})
	s.fail("lead", "task plan", Object{"title": "x", "repositories": a["repositories"], "issues": []string{"missing"}})
	s.fail("lead", "task plan", Object{"title": "x", "repositories": a["repositories"], "depends_on": []string{"missing"}})
	s.refused("lead", "task allocate", nil, "REQUIRES_CONFIRMATION")
	p := s.ok("lead", "task plan", a)
	b := p["baselines"].(Object)["web"].(Object)
	if b["ref"] != "refs/heads/main" || b["start"] != before || b["latest"] != nil || b["fetched_at"] != nil || p["plan"] == "" {
		t.Fatal(p)
	}
	// Dismissing the dialog leaves no allocation, sessions, refs or task files.
	if exists(s.file(meta+"/local/task-counter.yaml")) || exists(s.file(meta+"/tasks/1001")) || gitTest(t, web, "branch", "--list", "feat/*") != "" {
		t.Fatal("planning allocated a task")
	}
	all, err := w.tasks()
	must(t, err)
	if len(all) != 0 || s.ok("lead", "task plan", a)["plan"] != p["plan"] {
		t.Fatal("unstable or mutating preflight")
	}
	id := s.ok("lead", "task allocate", Object{"confirm": true})["id"].(string)
	s.bind("writer", id)
	a["id"], a["owner"], a["confirm"] = id, "writer", true
	s.refused("lead", "task create", a, "REQUIRES_PLAN")
	a["plan"] = p["plan"]
	s.refused("lead", "task create", a, "基线 base")
	a["repositories"] = p["repositories"]
	a["confirm"] = false
	s.refused("lead", "task create", a, "REQUIRES_CONFIRMATION")
	a["confirm"] = true
	s.refused("lead", "task create", a, "base_choice")
	for _, r := range a["repositories"].(Object) {
		r.(Object)["base_choice"] = "recommended"
	}
	repo := a["repositories"].(Object)["web"].(Object)
	repo["base_choice"] = "latest"
	s.refused("lead", "task create", a, "获取回执")
	repo["base_choice"] = "recommended"
	a["title"] = "用户修改后的名称"
	s.refused("lead", "task create", a, "PLAN_CHANGED")
	a["title"] = "产品选型"
	for _, field := range []string{"branch", "target"} {
		old := repo[field]
		repo[field] = "release/product"
		s.refused("lead", "task create", a, "PLAN_CHANGED")
		repo[field] = old
	}
	changeCommit(t, api, "version.txt", "new revision")
	s.refused("lead", "task create", a, "PLAN_CHANGED")
	if exists(s.file(meta+"/tasks/"+id)) || exists(s.tree(id, "web")) || gitTest(t, web, "branch", "--list", "feat/*") != "" || gitTest(t, api, "branch", "--list", "feat/*") != "" {
		t.Fatal("stale plan partially created branches")
	}
	fresh := productProposal()
	fresh["title"] = "选型能力对比"
	fresh["repositories"].(Object)["api"] = Object{"branch": "feat/product-selection"}
	s.ok("lead", "task create", s.confirmTask(fresh, id, "writer"))
	if s.task(id).Title != fresh["title"] {
		t.Fatal("lost the title confirmed in the new plan")
	}
	for _, name := range []string{"web", "api"} {
		tr := s.task(id).Repos[name]
		if tr.StartRef != "refs/heads/main" || tr.Branch != "feat/product-selection" || tr.Start != gitTest(t, s.file("repos/"+name), "rev-parse", "main") || gitTest(t, s.tree(id, name), "rev-parse", "HEAD") != tr.Start {
			t.Fatal("incorrect confirmed branch", tr)
		}
	}
}

func TestNewResearchTask(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	before := gitTest(t, s.file("repos/web"), "worktree", "list", "--porcelain")
	s.ok("lead", "issue put", Object{"id": "slow", "title": "选型速度慢", "actual": "每次选型等待很久"})
	id := s.ok("lead", "task allocate", Object{"confirm": true})["id"].(string)
	const name = "选型提速方案对比"
	in := Object{"id": id, "non_code": true, "title": name, "issues": []string{"slow"}, "confirm": true}
	s.ok("lead", "task create", in)
	s.ok("lead", "session bind", Object{"session": Object{"id": "writer", "role": "research", "task": id, "title": name}, "confirm": true})
	s.ok("writer", "research write", Object{"topic": name})
	record := s.task(id)
	issue, err := s.workspace("lead").issue("slow")
	must(t, err)
	if record.Title != name || len(record.Repos) != 0 || len(issue.Tasks) != 1 || issue.Tasks[0] != id || !exists(s.file("docs/research/"+name+"/调研.md")) {
		t.Fatal("research task lost the confirmed name, issue link or topic")
	}
	if before != gitTest(t, s.file("repos/web"), "worktree", "list", "--porcelain") {
		t.Fatal("research task changed the checkout")
	}
}

func TestResearchReferenceIsIndependentOfGitParent(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.ok("lead", "task create", Object{"id": "1001", "title": "选型提速调研", "non_code": true, "confirm": true})
	s.ok("lead", "research write", Object{"topic": "选型提速调研", "content": "比较分批查询与预加载"})
	const doc = "docs/research/选型提速调研/调研.md"
	const result = "artifacts/experiments/选型提速调研/runs/002/results/plan.txt"
	write(t, s.file(result), "预加载")
	s.refused("lead", "task plan", deriveInput("1001", "1002", "local"), "来源任务不存在或尚未就绪")

	// A reference can be present at creation or recorded in an existing task.
	proposal := productProposal()
	proposal["requirements"] = "参考 " + doc
	s.bind("dev", "1002")
	s.ok("lead", "task create", s.confirmTask(proposal, "1002", "dev"))
	task := s.task("1002")
	if !strings.Contains(content(t, s.file(meta+"/tasks/1002/requirements.md")), doc) || task.Parent != "" || task.Repos["web"].Base != "main" {
		t.Fatal("research reference changed the code source")
	}
	s.ok("dev", "task progress", Object{"id": task.ID, "revision": task.Rev, "summary": "参考第 2 轮 " + result})
	current := s.task(task.ID)
	if !strings.Contains(current.Summary, result) || current.Parent != "" || current.Repos["web"].Start != task.Repos["web"].Start {
		t.Fatal("adding evidence to an existing task changed the code source")
	}
	if content(t, s.file(doc)) != "比较分批查询与预加载" || content(t, s.file(result)) != "预加载" {
		t.Fatal("reusing research modified the original files")
	}
}

func TestTaskPlanExistingDependencies(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	first := s.confirmTask(productProposal(), "1", "dev-1")
	s.bind("dev-1", "1")
	s.ok("lead", "task create", first)
	head := changeCommit(t, s.tree("1", "web"), "feature.txt", "feature")
	proposal := productProposal()
	repo := proposal["repositories"].(Object)["web"].(Object)
	repo["branch"], repo["base"], repo["target"] = "fix/product-filter", "feat/product-selection", "main"
	s.refused("lead", "task plan", proposal, "depends_on")
	proposal["depends_on"] = []string{"1"}
	p := s.ok("lead", "task plan", proposal)
	if p["baselines"].(Object)["web"].(Object)["start"] != head {
		t.Fatal(p)
	}
	w := s.workspace("lead")
	taskInfo := task{ID: "2", Repos: map[string]*taskRepo{"web": {Branch: "fix/demo"}}}
	brokenRecord(t, w, "tasks/1/task.yaml", func() error { return w.checkBranchOwners(taskInfo) })
	prior := s.task("1")
	prior.State = "closed"
	must(t, prior.save(w))
	must(t, w.checkBranchOwners(taskInfo))
}

func TestTaskPlanManualAndLegacyBranches(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	web := s.file("repos/web")
	gitTest(t, web, "branch", "release/2.x")
	gitTest(t, web, "branch", "功能/在研")
	old := gitTest(t, web, "rev-parse", "release/2.x")
	changeCommit(t, web, "version.txt", "3")
	a := productProposal()
	r := a["repositories"].(Object)["web"].(Object)
	r["target"] = "release/2.x"
	for _, base := range []string{"local/preview", "missing", "refs/dev-mgmt/preview", "HEAD~1"} {
		r["base"] = base
		s.fail("lead", "task plan", a)
	}
	r["base"] = "release/2.x"
	for _, branch := range []string{"feat/产品选型", "fix/résumé", "错误", "fix/product selection", "-invalid", "main"} {
		r["branch"] = branch
		s.fail("lead", "task plan", a)
	}
	r["branch"] = "fix/product-selection"
	confirmed := s.confirmTask(a, "2", "dev-2")
	confirmed["repositories"].(Object)["web"].(Object)["base_choice"] = "custom"
	s.bind("dev-2", "2")
	s.ok("lead", "task create", confirmed)
	tr := s.task("2").Repos["web"]
	if tr.BaseChoice != "custom" || tr.Base != "release/2.x" || tr.Start != old || tr.Delivery.Target != "release/2.x" || gitTest(t, s.tree("2", "web"), "rev-parse", "HEAD") != old {
		t.Fatal("lost manual source or target", tr)
	}
	r = Object{"branch": "功能/在研"}
	legacy := Object{"id": "old", "title": "历史分支", "repositories": Object{"web": r}, "confirm": true}
	s.ok("lead", "task adopt", legacy)
	if gitTest(t, s.tree("old", "web"), "branch", "--show-current") != "功能/在研" {
		t.Fatal("renamed an existing branch")
	}
}

func TestTaskPlanLatest(t *testing.T) {
	s, original, remote := remoteSandbox(t)
	current := s.tree("1", "web")
	write(t, filepath.Join(current, "local.txt"), "manual")
	before := gitTest(t, original, "rev-parse", "HEAD")
	other := s.file("someone-else")
	gitTest(t, s.dir, "clone", "-q", remote, other)
	after := changeCommit(t, other, "latest.txt", "remote change")
	gitTest(t, other, "push", "origin", "main")
	w := s.workspace("lead")
	// Any network query, fetch, worktree or ref write would fail this preflight.
	readOnly := *w
	readOnly.gitOutput = func(c *exec.Cmd) ([]byte, error) {
		switch gitArgs(c)[0] {
		case "fetch", "ls-remote", "worktree", "update-ref", "switch", "rebase":
			t.Fatal("planning must stay local and read only", gitArgs(c))
		}
		return w.gitOutput(c)
	}
	_, err := planTask(&readOnly, createTaskArgs{Title: "产品选型", Repos: map[string]repoRequest{"web": {Branch: "feat/product-selection"}}})
	must(t, err)
	initial := s.ok("lead", "task plan", productProposal())
	option := initial["baselines"].(Object)["web"].(Object)
	latest := option["latest"].(Object)
	if option["start"] != before || latest["expected_ref"] != "refs/remotes/origin/main" || latest["base"] != "main" || gitTest(t, original, "rev-parse", "origin/main") != before {
		t.Fatal(option)
	}
	s.refused("lead", "git fetch", latest, "REQUIRES_CONFIRMATION")
	latest["confirm"] = true
	gitTest(t, original, "remote", "set-url", "origin", other)
	s.refused("lead", "git fetch", latest, "PLAN_CHANGED")
	gitTest(t, original, "remote", "set-url", "origin", remote)
	got := s.ok("lead", "git fetch", latest)
	currentPlan := s.ok("lead", "task plan", productProposal())
	chosen := currentPlan["baselines"].(Object)["web"].(Object)
	if chosen["start"] != after || chosen["ref"] != latest["expected_ref"] || chosen["fetched_at"] != got["at"] || currentPlan["plan"] == initial["plan"] {
		t.Fatal(chosen, got)
	}
	s.bind("worker", "2")
	a := productProposal()
	a["id"], a["owner"], a["confirm"], a["repositories"], a["plan"] = "2", "worker", true, currentPlan["repositories"], initial["plan"]
	a["repositories"].(Object)["web"].(Object)["base_choice"] = "latest"
	s.refused("lead", "task create", a, "PLAN_CHANGED")
	a["plan"] = currentPlan["plan"]
	s.ok("lead", "task create", a)
	tr := s.task("2").Repos["web"]
	if tr.BaseChoice != "latest" || tr.BaseFetchedAt != got["at"] || tr.StartRef != got["ref"] {
		t.Fatal(tr)
	}
	if gitTest(t, s.tree("2", "web"), "rev-parse", "HEAD") != after || gitTest(t, original, "rev-parse", "HEAD") != before || gitTest(t, current, "rev-parse", "HEAD") != before || content(t, filepath.Join(current, "local.txt")) != "manual" {
		t.Fatal("latest selection touched another branch or used the wrong commit")
	}
}
