package dm

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSharedRemoteChecks(t *testing.T) {
	s, repo, remote, old := publishedBranch(t)
	q := Object{"id": "1", "repo": "web", "collaboration": "guess"}
	s.refused("lead", "git sync-plan", q, "协作方式")
	q["collaboration"], q["rewrite_authorized"] = "solo", true
	s.planSync("1", q)
	a := s.tree("1", "web")
	gitTest(t, remote, "update-ref", "refs/heads/feat/1", "main", old)
	s.refused("dev-1", "git sync", q, "REMOTE_CHANGED")
	gitTest(t, remote, "update-ref", "refs/heads/feat/1", old)
	gitTest(t, repo, "remote", "set-url", "--push", "origin", s.file("another.git"))
	s.refused("dev-1", "git sync", q, "远端缺失")
	gitTest(t, repo, "remote", "set-url", "--push", "origin", remote)
	if gitTest(t, a, "rev-parse", "HEAD") != old {
		t.Fatal("changed without valid remote")
	}
	// A manual rewrite without a plugin checkpoint cannot grant a lease.
	gitTest(t, a, "rebase", "main")
	s.refused("dev-1", "git push", Object{"id": "1", "repo": "web", "account": "mock", "force_with_lease": old}, "变基记录")
	s.refused("lead", "git sync-plan", Object{"id": "1", "repo": "web", "strategy": "invalid"}, "策略")
	changeCommit(t, repo, "later", "more")
	s.refused("lead", "git sync-plan", Object{"id": "1", "repo": "web", "collaboration": "solo"}, "原推送版本")
	item := s.task("1")
	item.Repos["web"].Pushed = old[:8]
	_, e := s.workspace("lead").planSync(item, syncArgs{ID: "1", Repo: "web", Collaboration: "solo"}, at(a))
	wantError(t, e, "完整提交号")
	item.Repos["web"].Pushed = old
	item.Repos["web"].Merged = old
	must(t, item.save(s.workspace("lead")))
	s.refused("lead", "git sync-plan", Object{"id": "1", "repo": "web", "collaboration": "solo"}, "已合入")
}

func TestSharedInterruptedRewrite(t *testing.T) {
	s, repo, remote, old := publishedBranch(t)
	a := s.tree("1", "web")
	w := s.workspace("dev-1")
	q := Object{"collaboration": "solo", "rewrite_authorized": true}
	p := s.planSync("1", q)
	in := syncArgs{ID: "1", Repo: "web", BaseID: p["base_id"].(string), Plan: p["plan"].(string), Collaboration: "solo", Confirm: true, RewriteAuthorized: true}
	_, e := gitSync(rejectRecord(t, w, "tasks/1/task.yaml", 2), in)
	wantError(t, e, errInterrupted.Error())
	actual := gitTest(t, a, "rev-parse", "HEAD")
	tr := s.task("1").Repos["web"]
	if tr.PendingSync == nil || actual == old || tr.Rewrite != nil || tr.Pushed != old {
		t.Fatal(tr)
	}
	restore := Object{"id": "1", "repo": "web"}
	s.refused("dev-1", "git push", restore, "SYNC_PENDING")
	receipt := s.ok("lead", "git sync-resume", restore)
	restore["plan"], restore["confirm"], restore["evidence"] = receipt["plan"], true, "核对原提交、实际变基结果和工作树"
	s.ok("dev-1", "git sync-resume", restore)
	first := s.task("1").Repos["web"].Rewrite
	if first == nil || first.After != actual || first.Scope.Expected != old {
		t.Fatal("lease history lost after resume", first)
	}
	// Another authorized local rebase does not change the leased remote tip.
	changeCommit(t, repo, "later", "next")
	s.refused("lead", "git sync-plan", q, "base_id")
	delete(q, "base_id")
	s.planSync("1", q)
	after := s.ok("dev-1", "git sync", q)["after"]
	last := s.task("1").Repos["web"].Rewrite
	if last.Ref != first.Ref || last.After != after || last.Plan == first.Plan || last.Before != old {
		t.Fatal(last)
	}
	// The server can deny a non-fast-forward update even with a correct lease.
	push := pushArgs{ID: "1", Repo: "web", Account: "me", ForceWithLease: old}
	r, e := gitPush(w, push)
	must(t, e)
	push.Plan, push.Confirm = r.(Object)["plan"].(string), true
	gitTest(t, remote, "config", "receive.denyNonFastForwards", "true")
	_, e = gitPush(w, push)
	wantError(t, e, "git push")
	if gitTest(t, remote, "rev-parse", "feat/1") != old || s.task("1").Repos["web"].Rewrite == nil {
		t.Fatal("rejected update recorded as successful")
	}
	gitTest(t, remote, "config", "receive.denyNonFastForwards", "false")
	_, e = gitPush(rejectGit(t, w, 2, "ls-remote"), push)
	wantError(t, e, "未能核实")
	if gitTest(t, remote, "rev-parse", "feat/1") != after || s.task("1").Repos["web"].Pushed != old {
		t.Fatal("lost response recorded as successful")
	}
	noWrite := *w
	noWrite.gitOutput = func(c *exec.Cmd) ([]byte, error) {
		if gitArgs(c)[0] == "push" {
			t.Fatal("repeated remote update")
		}
		return w.gitOutput(c)
	}
	push.Confirm, push.ForceWithLease = false, ""
	r, e = gitPush(&noWrite, push)
	must(t, e)
	push.Plan, push.Confirm = r.(Object)["plan"].(string), true
	r, e = gitPush(&noWrite, push)
	must(t, e)
	if r.(Object)["verified"] != after || s.task("1").Repos["web"].Rewrite != nil {
		t.Fatal("missing recovered receipt")
	}
}

func TestSharedLeaseIntegrity(t *testing.T) {
	s, repo, _, old := publishedBranch(t)
	w := s.workspace("dev-1")
	a := s.tree("1", "web")
	q := Object{"collaboration": "solo", "rewrite_authorized": true}
	s.planSync("1", q)
	s.ok("dev-1", "git sync", q)
	item := s.task("1")
	tr := item.Repos["web"]
	g := at(a)
	b := *tr.Rewrite
	must(t, b.verify(g, tr, "1", b.After))
	_, e := w.planLease(g, item, "web", old, b.Before)
	wantError(t, e, "本地历史")
	_, e = w.planLease(g, item, "web", old, "bad")
	wantError(t, e, "本地历史")
	for _, change := range []func(*branchRewrite){
		func(c *branchRewrite) { c.Scope.Expected = c.After }, func(c *branchRewrite) { c.Scope.Branch = "main" },
		func(c *branchRewrite) { c.Scope.Binding = "stale" }, func(c *branchRewrite) { c.Before = c.After },
		func(c *branchRewrite) { c.Ref += "missing" }, func(c *branchRewrite) { c.Ref = "HEAD" },
	} {
		copy := b
		change(&copy)
		wantError(t, copy.verify(g, tr, "1", b.After), "")
	}
	v := rejectGit(t, w, 1, "rev-list", "--count")
	_, e = v.planLease(v.git(a), item, "web", old, b.After)
	wantError(t, e, errInterrupted.Error())
	brokenRecord(t, w, "tasks/1/task.yaml", func() error { _, err := w.planLease(g, item, "web", old, b.After); return err })
	tr.Rewrite.Ref += "stale"
	changeCommit(t, repo, "again", "another")
	_, e = w.planSync(item, syncArgs{ID: "1", Repo: "web", Collaboration: "solo"}, g)
	wantError(t, e, "恢复引用")
	*tr.Rewrite = b
	s.derive("1", "2", "local")
	other := s.task("2")
	other.Repos["web"].Delivery.Source = tr.Delivery.Source
	must(t, other.save(w))
	_, e = w.planLease(g, item, "web", old, b.After)
	wantError(t, e, "同一远端")
	other.Repos["web"].Delivery.Source = "perf/2"
	must(t, other.save(w))
	v = rejectGit(t, w, 1, "rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/perf/2^{commit}")
	_, e = v.planLease(v.git(a), item, "web", old, b.After)
	wantError(t, e, errInterrupted.Error())
	// Never replace unrelated fetch history or move a tracking ref here.
	path := fetchFile("web", "origin/feat/1")
	rec := fetched{"web", "origin/feat/1", "refs/remotes/origin/feat/1", b.Scope.Binding, b.After, now()}
	must(t, w.save(path, rec))
	must(t, w.refreshSource(g, "web", tr, b.Before))
	rec.SHA = old
	must(t, w.save(path, rec))
	must(t, w.refreshSource(g, "web", tr, b.After))
	var check fetched
	must(t, w.read(path, &check))
	if check.SHA != old {
		t.Fatal("unexpected tracking update")
	}
	brokenRecord(t, w, path, func() error { return w.refreshSource(g, "web", tr, b.After) })
	// The preserved history must include the exact old remote version.
	tr.Pushed = ""
	b.Scope.Expected = b.After
	wantError(t, b.verify(g, tr, "1", b.After), "原推送")
}

func TestSharedTrackingAndLocalOnly(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a := s.tree("1", "web")
	before := changeCommit(t, a, "new", "adopted")
	gitTest(t, a, "push", "-u", "origin", "feat/1")
	changeCommit(t, repo, "upstream", "C")
	q := Object{"collaboration": "solo", "rewrite_authorized": true}
	w := s.workspace("dev-1")
	v := rejectGit(t, w, 1, "rev-parse", "--quiet", "--verify", "--end-of-options", "refs/remotes/origin/feat/1^{commit}")
	_, e := v.planSync(s.task("1"), syncArgs{ID: "1", Repo: "web", Collaboration: "solo"}, v.git(a))
	wantError(t, e, errInterrupted.Error())
	s.planSync("1", q)
	after := s.ok("dev-1", "git sync", q)["after"]
	push := Object{"id": "1", "repo": "web", "account": "mock"}
	p := s.ok("dev-1", "git push", push)
	push["plan"], push["force_with_lease"], push["confirm"] = p["plan"], before, true
	s.ok("dev-1", "git push", push)
	if gitTest(t, remote, "rev-parse", "feat/1") != after {
		t.Fatal("tracking-only update failed")
	}
	// A manual indication of sharing must not invent a remote receipt.
	s.create("4", "web")
	changeCommit(t, s.tree("4", "web"), "four", "own")
	changeCommit(t, repo, "main2", "another")
	q = Object{"shared": true, "collaboration": "solo", "rewrite_authorized": true}
	if p := s.planSync("4", q); p["rewrite"].(Object)["expected_remote"] != "" {
		t.Fatal(p)
	}
	s.ok("dev-4", "git sync", q)
	if s.task("4").Repos["web"].Rewrite != nil {
		t.Fatal("created a lease without a remote")
	}
	s.refused("dev-4", "git push", Object{"id": "4", "repo": "web", "account": "mock", "force_with_lease": strings.Repeat("a", 40)}, "不允许强推")
	s.publish("4")
}

func TestSharedMergeAndNestedImpact(t *testing.T) {
	s, repo, remote, old := publishedBranch(t)
	a := s.tree("1", "web")
	req := Object{"strategy": "merge", "collaboration": "solo"}
	p := s.planSync("1", req)
	merged := s.ok("dev-1", "git sync", req)["after"]
	if gitTest(t, a, "show", "-s", "--format=%P", "HEAD") != old+" "+p["base_id"].(string) || s.publish("1") != merged || gitTest(t, remote, "rev-parse", "feat/1") != merged {
		t.Fatal("merge must preserve both heads and allow a normal push")
	}
	changeCommit(t, repo, "more", "upstream")
	req = Object{"collaboration": "solo"}
	if plan := s.planSync("1", req); plan["action"] != "merge" || plan["recommended"] != "merge" || plan["rewrite"] != nil {
		t.Fatal("cannot flatten earlier merge", plan)
	}
	s.refused("lead", "git sync-plan", Object{"id": "1", "repo": "web", "collaboration": "solo", "strategy": "rebase"}, "合并提交")
	s.derive("1", "2", "pushed")
	changeCommit(t, s.tree("2", "web"), "b", "child")
	s.derive("2", "3", "local")
	g := at(a)
	root, child, other := s.task("1"), s.task("2"), s.task("3")
	// An archived intermediate does not hide an active grandchild. A generic
	// service dependency has no Git lineage, even in the same workspace.
	child.State = "closed"
	service := task{ID: "ops", Depends: []string{"1"}}
	legacy := task{ID: "old", Repos: map[string]*taskRepo{"web": {Branch: "legacy", Base: "origin/feat/1", Start: old}}}
	review := task{ID: "review", Repos: map[string]*taskRepo{"web": {Branch: "another", ReviewTarget: "feat/1", Review: "https://example.invalid/mr/12"}}}
	plan := syncPlan{Repo: "web"}
	must(t, plan.downstream([]task{service, child, other, legacy, review}, g, root))
	if len(plan.Impact) != 3 || plan.Impact[0].Relation != "legacy_base" || plan.Impact[1].Relation != "target" || plan.Impact[2].Parent != "2" || plan.Impact[2].ID != "3" {
		t.Fatal(plan.Impact)
	}
	child.Repos["web"].Origin.Resolution = "independent"
	plan = syncPlan{Repo: "web"}
	must(t, plan.downstream([]task{child, other}, g, root))
	if len(plan.Impact) != 0 {
		t.Fatal("resolved link still counted")
	}
	wantError(t, plan.downstream([]task{legacy, legacy}, g, root), "环或重复")
}

func TestSharedAbortAndBlockedMerge(t *testing.T) {
	s, repo, remote, old := publishedBranch(t)
	a := s.tree("1", "web")
	changeCommit(t, repo, "feature", "incompatible")
	req := Object{"strategy": "merge"}
	s.planSync("1", req)
	s.refused("dev-1", "git sync", req, "MERGE_REVIEW_REQUIRED")
	if gitTest(t, a, "rev-parse", "HEAD") != old || s.task("1").Repos["web"].PendingSync != nil {
		t.Fatal("merge simulation changed task")
	}
	req = Object{"collaboration": "solo", "rewrite_authorized": true}
	s.planSync("1", req)
	s.refused("dev-1", "git sync", req, "同步未完成")
	gitTest(t, a, "rebase", "--abort")
	resume := Object{"id": "1", "repo": "web"}
	p := s.ok("dev-1", "git sync-resume", resume)
	if p["action"] != "aborted" {
		t.Fatal(p)
	}
	resume["plan"], resume["confirm"], resume["evidence"] = p["plan"], true, "已中止冲突，核对工作树和原提交"
	s.ok("dev-1", "git sync-resume", resume)
	tr := s.task("1").Repos["web"]
	if tr.Rewrite != nil || tr.PendingSync != nil || gitTest(t, a, "rev-parse", "HEAD") != old || gitTest(t, remote, "rev-parse", "feat/1") != old {
		t.Fatal("abort left a lease or changed a tip")
	}
}
