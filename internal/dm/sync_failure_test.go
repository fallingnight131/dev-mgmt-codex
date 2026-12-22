package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncPlanFailedReads(t *testing.T) {
	s, repo, b := syncFixture(t)
	w := s.workspace("lead")
	child := s.task("2")
	parent := s.task("1")
	in := syncArgs{ID: "2", Repo: "web"}
	before := gitTest(t, b, "rev-parse", "HEAD")
	tip := child.Repos["web"].Origin.Tip
	base := gitTest(t, repo, "rev-parse", "main")
	p, err := w.planSync(child, in, w.git(b))
	must(t, err)
	// A failed probe must not make a branch private, treat an unverifiable
	// merge as complete or infer an empty worktree.
	for _, args := range [][]string{
		{"rev-parse", "--quiet", "--verify", "--end-of-options", "HEAD^{commit}"},
		{"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/feat/1^{commit}"},
		{"merge-base", "--is-ancestor", tip, base},
		{"merge-base", "--is-ancestor", tip, before},
		{"merge-base", "--is-ancestor", base, before},
		{"merge-base", "--is-ancestor", before, base},
		{"merge-base", "--all", tip, base},
		{"for-each-ref", "--format=%(upstream)", "refs/heads/feat/1"},
		{"for-each-ref", "--format=%(refname)", "refs/remotes/*/perf/2"},
		{"rev-list", "--merges"},
		{"rev-list", "--reverse", "--parents"},
		{"status", "--porcelain=v1"},
	} {
		v := rejectGit(t, w, 1, args...)
		if _, e := v.planSync(child, in, v.git(b)); e == nil {
			t.Fatal("accepted failed read", args)
		}
	}
	_, err = gitSyncPlan(rejectGit(t, w, 1, "rev-parse", "--absolute-git-dir"), in)
	wantError(t, err, "")
	v := rejectGit(t, w, 1, "for-each-ref", "--format=%(upstream)", "refs/heads/perf/2")
	wantError(t, p.relationships(v, v.git(b), parent), "")
	brokenRecord(t, w, "repositories.yaml", func() error { _, e := w.planSync(child, in, at(b)); return e })
	brokenRecord(t, w, "tasks/2/task.yaml", func() error { return p.relationships(w, at(b), parent) })
	write(t, filepath.Join(b, "uncommitted"), "mine")
	v = rejectGit(t, w, 1, "diff", "--no-ext-diff")
	_, err = v.planSync(child, in, v.git(b))
	wantError(t, err, "")
	if gitTest(t, b, "rev-parse", "HEAD") != before || content(t, filepath.Join(b, "uncommitted")) != "mine" {
		t.Fatal("planning changed B")
	}
	// The published source may have a different name than the local branch.
	tr := child.Repos["web"]
	tr.Delivery.Source = "other-name"
	gitTest(t, b, "update-ref", "refs/remotes/origin/other-name", before)
	if shared, e := at(b).sharedBranch(tr); e != nil || !shared {
		t.Fatal("tracking name not detected", e)
	}
	gitTest(t, b, "branch", "--set-upstream-to=origin/main")
	if shared, e := at(b).sharedBranch(tr); e != nil || !shared {
		t.Fatal("upstream not detected", e)
	}
	p.Inherited = p.Count + 1
	// A missing physical parent boundary must not be silently approximated.
	if _, _, err := at(b).linearRange(tip, before, base); err == nil {
		t.Fatal("unknown split")
	}
	if _, _, err := at(b).linearRange(base, before, tip); err == nil {
		t.Fatal("non-contiguous history")
	}
	p.Base = p.Replay
	if _, err = p.appliedAfter(at(b), before); err == nil {
		t.Fatal("out of bounds parent")
	}
}

func TestSyncPlanParentChangesAndDrift(t *testing.T) {
	s, repo, b := syncFixture(t)
	a := s.tree("1", "web")
	w := s.workspace("dev-2")
	initial := s.task("2").Repos["web"].Origin.Tip
	base := gitTest(t, repo, "rev-parse", "HEAD")
	_, e := gitSync(w, s.plannedSyncArgs("rebase"))
	must(t, e)
	tr := s.task("2").Repos["web"]
	mapped := tr.Origin.Applied
	child := gitTest(t, b, "rev-parse", "HEAD")
	in := Object{"id": "2", "repo": "web", "parent_version": "local"}
	s.refused("lead", "git sync-plan", in, "已经带入")
	next := changeCommit(t, a, "later", "new parent")
	s.refused("lead", "git sync-plan", in, "不包含已同步主干")
	s.refused("lead", "task dependency", Object{"id": "2", "repo": "web", "action": "inherit", "evidence": "核实并申请合并范围"}, "新提交")
	v := rejectGit(t, w, 1, "merge-base", "--is-ancestor", base, next)
	_, e = gitSyncPlan(v, syncArgs{ID: "2", Repo: "web", ParentVersion: "local"})
	wantError(t, e, "")
	gitTest(t, a, "merge", "--no-edit", "main")
	in["strategy"] = "merge"
	s.refused("lead", "git sync-plan", in, "父历史已改写")
	delete(in, "strategy")
	p := s.planSync("2", in)
	if p["replay_from"] != mapped || p["base_id"] != gitTest(t, a, "rev-parse", "HEAD") {
		t.Fatal(p)
	}
	in["replay_from"] = initial
	s.refused("dev-2", "git sync", in, "replay_from")
	delete(in, "replay_from")
	s.ok("dev-2", "git sync", in)
	if gitTest(t, b, "rev-parse", "HEAD^") != p["base_id"] || gitTest(t, b, "diff", "--name-only", "feat/1...HEAD") != "speed" {
		t.Fatal("wrong restack")
	}
	gitTest(t, a, "update-ref", "refs/heads/feat/1", initial)
	s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web", "parent_version": "local"}, "更早")
	gitTest(t, repo, "update-ref", "refs/heads/main", base+"^")
	s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web"}, "不包含上次")
	gitTest(t, repo, "update-ref", "refs/heads/main", base)
	gitTest(t, b, "update-ref", "refs/heads/perf/2", child)
	s.refused("lead", "git sync-plan", Object{"id": "2", "repo": "web"}, "派生分界")
}

func TestSyncPendingBlocksHandover(t *testing.T) {
	s, _, b := syncFixture(t)
	w := s.workspace("dev-2")
	_, e := gitSync(rejectRecord(t, w, "tasks/2/task.yaml", 2), s.plannedSyncArgs("merge"))
	wantError(t, e, errInterrupted.Error())
	tr := s.task("2")
	cp := tr.Repos["web"].PendingSync
	wantError(t, w.checkBinding(tr, "web", at(b)), "SYNC_PENDING")
	body := Object{"id": "2", "repo": "web"}
	s.refused("lead", "task dependency", Object{"id": "2", "repo": "web", "action": "inherit", "evidence": "提前确认交接"}, "SYNC_PENDING")
	if dep := s.ok("lead", "task dependency", body); dep["pending_sync"] != true {
		t.Fatal(dep)
	}
	s.fail("ops", "git sync-resume", body)
	s.fail("lead", "git sync-resume", Object{"id": "missing", "repo": "web"})
	args := syncResumeArgs{ID: "2", Repo: "web"}
	brokenRecord(t, w, recoveryName("2", "web"), func() error { _, err := gitSyncResume(w, args); return err })
	for _, prefix := range [][]string{{"rev-parse", "--absolute-git-dir"}, {"rev-parse", "--quiet", "--verify", "--end-of-options", "HEAD^{commit}"}, {"merge-base", "--is-ancestor"}, {"show", "-s"}} {
		_, e = gitSyncResume(rejectGit(t, w, 1, prefix...), args)
		wantError(t, e, "")
	}
	plan := s.ok("lead", "git sync-resume", body)
	args.Confirm, args.Plan, args.Evidence = true, plan["plan"].(string), "检查了合并双方和实际暂存内容"
	_, e = gitSyncResume(rejectRecord(t, w, "/sync/web/", 1), args)
	wantError(t, e, errInterrupted.Error())
	if s.task("2").Repos["web"].PendingSync == nil {
		t.Fatal("lost checkpoint")
	}
	gitTest(t, b, "update-ref", "refs/heads/perf/2", cp.Sync.Base)
	s.refused("dev-2", "git sync-resume", body, "合并结果")
	newTree := s.file("temp-tree")
	must(t, os.Rename(b, newTree))
	_, e = gitSyncResume(w, args)
	wantError(t, e, "")
	must(t, os.Rename(newTree, b))
}
