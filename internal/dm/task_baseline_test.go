package dm

import (
	"path/filepath"
	"testing"
)

func TestTaskPlanMissingRemoteAndUpstream(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	w := s.workspace("lead")
	r, g, err := w.repo("web")
	must(t, err)
	// Publish a maintenance line in the fixture without updating the client's
	// tracking ref. A plan may offer to fetch it, but must not grant creation.
	gitTest(t, remote, "branch", "release/2.x", "main")
	request := productProposal()
	entry := request["repositories"].(Object)["web"].(Object)
	entry["base"], entry["target"] = "origin/release/2.x", "release/2.x"
	plan := s.ok("lead", "task plan", request)
	b := plan["baselines"].(Object)["web"].(Object)
	if plan["plan"] != "" || b["missing"] != true || b["start"] != "" || b["ref"] != "refs/remotes/origin/release/2.x" {
		t.Fatal("missing remote branch should not produce a usable plan", plan)
	}
	s.bind("dev-2", "2")
	s.refused("lead", "task create", Object{"id": "2", "owner": "dev-2", "title": request["title"], "repositories": request["repositories"], "plan": "invalid", "confirm": true}, "缺少本地基线")
	if exists(s.file(meta+"/tasks/2")) || exists(s.tree("2", "web")) {
		t.Fatal("created task on missing branch")
	}
	f := b["latest"].(Object)
	f["confirm"] = true
	receipt := s.ok("lead", "git fetch", f)
	plan = s.ok("lead", "task plan", request)
	b = plan["baselines"].(Object)["web"].(Object)
	if plan["plan"] == "" || b["start"] != receipt["sha"] || b["fetched_at"] != receipt["at"] || b["missing"] != nil {
		t.Fatal(plan)
	}
	gitTest(t, repo, "branch", "--track", "develop", "origin/release/2.x")
	c, err := w.catalog()
	must(t, err)
	r.Base = "develop"
	r.Delivery.Target = "release/2.x"
	c.Repos["web"] = r
	must(t, w.save("repositories.yaml", c))
	proposal := productProposal()
	plan = s.ok("lead", "task plan", proposal)
	b = plan["baselines"].(Object)["web"].(Object)
	f = b["latest"].(Object)
	if b["ref"] != "refs/heads/develop" || f["base"] != "develop" || f["expected_ref"] != "refs/remotes/origin/release/2.x" {
		t.Fatal("assumed the primary instead of the actual upstream", b)
	}
	f["confirm"] = true
	gitTest(t, repo, "branch", "--set-upstream-to=origin/main", "develop")
	s.refused("lead", "git fetch", f, "PLAN_CHANGED")
	gitTest(t, repo, "branch", "--set-upstream-to=origin/release/2.x", "develop")
	other := s.file("publisher")
	gitTest(t, s.dir, "clone", "-q", "-b", "release/2.x", remote, other)
	newest := changeCommit(t, other, "change.txt", "maintenance update")
	gitTest(t, other, "push", "origin", "release/2.x")
	s.ok("lead", "git fetch", f)
	fresh := s.confirmTask(proposal, "2", "dev-2")
	fresh["repositories"].(Object)["web"].(Object)["base_choice"] = "latest"
	s.ok("lead", "task create", fresh)
	tr := s.task("2").Repos["web"]
	if tr.Start != newest || tr.StartRef != "refs/remotes/origin/release/2.x" || tr.Base != "develop" || tr.Delivery.Target != "release/2.x" || gitTest(t, repo, "rev-parse", "develop") == newest || gitTest(t, repo, "rev-parse", "main") == newest {
		t.Fatal("lost confirmed remote or rewrote a local branch", tr)
	}
	gitTest(t, repo, "branch", "--unset-upstream", "develop")
	_, err = w.baseID("web", r, g, "develop")
	wantError(t, err, "绑定变化")
	_, err = gitFetch(w, fetchArgs{Repo: "web", Base: "develop", Confirm: true})
	wantError(t, err, "明确登记远端")
	for _, caller := range []func(*workspace) error{
		func(v *workspace) error { _, e := v.baseID("web", r, v.git(repo), "develop"); return e },
		func(v *workspace) error {
			_, e := gitFetch(v, fetchArgs{Repo: "web", Base: "develop", Confirm: true})
			return e
		},
	} {
		wantError(t, caller(rejectGit(t, w, 1, "for-each-ref")), errInterrupted.Error())
	}
}

func TestTaskPlanRemoteMismatch(t *testing.T) {
	s, original, _ := remoteSandbox(t)
	w := s.workspace("lead")
	in := createTaskArgs{Title: "产品选型", Repos: map[string]repoRequest{"web": {Branch: "feat/product-selection"}}}
	// Delivery lookup succeeds but the fetch URL becomes unreadable.
	_, e := planTask(rejectGit(t, w, 3, "remote", "get-url", "--all"), in)
	wantError(t, e, errInterrupted.Error())
	s.ok("lead", "git fetch", Object{"repo": "web", "confirm": true})
	gitTest(t, original, "remote", "set-url", "origin", s.file("different.git"))
	s.refused("lead", "task plan", productProposal(), "基线绑定变化")
	if exists(s.file(meta + "/local/task-counter.yaml")) {
		t.Fatal("preflight reserved an ID")
	}
}

func TestAdoptNewBranchStartMustBeConfirmed(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "main")
	head := gitTest(t, p, "rev-parse", "HEAD")
	gitTest(t, p, "branch", "legacy")
	partialChanges(t, p)
	s.setup(Object{"web": Object{"path": "repos/web"}})
	w := s.workspace("lead")
	r, g, e := w.repo("web")
	must(t, e)
	repo := Object{"branch": "feat/recover-selection"}
	in := Object{"id": "42", "title": "接管原工作", "confirm": true, "repositories": Object{"web": repo}}
	s.refused("lead", "task adopt", in, "adopt_head")
	repo["adopt_head"] = "wrong"
	s.refused("lead", "task adopt", in, "adopt_head")
	repo["branch"] = "legacy"
	s.refused("lead", "task adopt", in, "仅在接管时新建")
	repo["branch"] = "feat/原工作"
	s.refused("lead", "task adopt", in, "英文")
	verifyChanges(t, p)
	for _, old := range []string{"", "moved"} {
		tr := &taskRepo{Branch: "feat/recover-selection", Adopted: true, AdoptHead: old}
		item := task{ID: "42", Repos: map[string]*taskRepo{"web": tr}}
		e = w.takeover(item, "web", g, r, s.tree("42", "web"))
		wantError(t, e, map[bool]string{true: "不存在", false: "待核对"}[old == ""])
	}
	if exists(s.file(meta+"/tasks/42")) || exists(s.tree("42", "web")) || gitTest(t, p, "stash", "list") != "" {
		t.Fatal("invalid plan changed original work")
	}
	repo["branch"], repo["adopt_head"] = "feat/recover-selection", head
	s.ok("lead", "task adopt", in)
	verifyChanges(t, s.tree("42", "web"))
	if content(t, filepath.Join(p, "main.txt")) != "base\n" || s.task("42").Repos["web"].AdoptHead != head {
		t.Fatal("incorrect origin after adoption")
	}
}
