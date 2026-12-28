package dm

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileExternalGit(t *testing.T) {
	s, _, remote := remoteSandbox(t)
	p := s.tree("1", "web")
	w := s.workspace("lead")
	orig := w.gitOutput
	w.gitOutput = func(cmd *exec.Cmd) ([]byte, error) {
		switch gitArgs(cmd)[0] {
		case "push", "commit", "fetch", "merge", "restore", "reset":
			t.Fatal("observation mutated git")
		}
		return orig(cmd)
	}
	a := reconcileArgs{Kind: "git", ID: "1", Repo: "web"}
	obs, e := reconcile(w, a)
	must(t, e)
	if obs.(Object)["owner"] != "dev-1" {
		t.Fatal(obs)
	}
	a.Confirm = true
	_, e = reconcile(w, a)
	wantError(t, e, "仅盘点")
	a.Confirm = false
	a.Kind = "commit"
	_, e = reconcile(w, a)
	wantError(t, e, "身份")
	gitTest(t, p, "config", "user.name", "Tester")
	gitTest(t, p, "config", "user.email", "test@example.invalid")
	a.Head = changeCommit(t, p, "data", "saved externally")
	write(t, filepath.Join(p, "notes.md"), "unrelated")
	gitTest(t, p, "add", "notes.md")
	idx := gitTest(t, p, "write-tree")
	a.Tree = "bad"
	_, e = reconcile(w, a)
	wantError(t, e, "PLAN_CHANGED")
	a.Tree = gitTest(t, p, "rev-parse", "HEAD^{tree}")
	a.Base = gitTest(t, p, "rev-parse", "HEAD^")
	a.Confirm = true
	_, e = reconcile(s.workspace("ops"), a)
	wantError(t, e, "负责")
	_, e = reconcile(w, a)
	wantError(t, e, "PLAN_CHANGED")
	a.Confirm = false
	got, e := reconcile(w, a)
	must(t, e)
	a.Plan = got.(Object)["plan"].(string)
	a.Confirm = true
	_, e = reconcile(w, a)
	must(t, e)
	got, e = reconcile(w, a)
	must(t, e)
	if got.(Object)["recorded"] != true || got.(Object)["verification"] != nil {
		t.Fatal(got)
	}
	a.Kind = "push"
	a.Confirm = false
	_, e = reconcile(w, a)
	wantError(t, e, "REMOTE_CHANGED")
	gitTest(t, p, "push", "origin", "HEAD:refs/heads/feat/1")
	got, e = reconcile(w, a)
	must(t, e)
	if s.task("1").Repos["web"].Pushed != "" {
		t.Fatal("preflight wrote")
	}
	a.Plan = got.(Object)["plan"].(string)
	a.Confirm = true
	_, e = reconcile(rejectRecord(t, w, "/push/", 1), a)
	wantError(t, e, errInterrupted.Error())
	a.Confirm = false
	got, e = reconcile(w, a)
	must(t, e)
	a.Plan = got.(Object)["plan"].(string)
	a.Confirm = true
	_, e = reconcile(w, a)
	must(t, e)
	got, e = reconcile(w, a)
	must(t, e)
	if got.(Object)["recorded"] != true || gitTest(t, remote, "rev-parse", "feat/1") != a.Head || gitTest(t, p, "write-tree") != idx {
		t.Fatal(got)
	}
	a.Kind = "review"
	a.Review = &reviewArgs{ID: "another"}
	_, e = reconcile(w, a)
	wantError(t, e, "任务")
	a.Review = &reviewArgs{Source: "feat/1", Target: "main", Platform: "github", Head: a.Head, URL: "https://example.invalid/org/web/pull/1", State: "open", Evidence: "API"}
	a.Confirm = false
	_, e = reconcile(w, a)
	must(t, e)
	if s.task("1").Repos["web"].Review != "" {
		t.Fatal("preview mutated review")
	}
	a.Confirm = true
	_, e = reconcile(w, a)
	must(t, e)
	a.Review = nil
	_, e = reconcile(w, a)
	must(t, e)
	a.Kind = "commit"
	changeCommit(t, p, "other", sampleAssignment+"synthetic-long-enough")
	_, e = reconcile(w, a)
	wantError(t, e, "PLAN_CHANGED")
	a.Head, a.Tree, a.Base = "", "", ""
	got, e = reconcile(w, a)
	wantError(t, e, "SECRET_REVIEW_REQUIRED")
	if len(got.(Object)["findings"].([]secretFinding)) != 1 {
		t.Fatal(got)
	}
	_, e = reconcile(w, reconcileArgs{Kind: "invalid"})
	wantError(t, e, "范围")
	_, e = reconcile(w, reconcileArgs{Kind: "git", ID: "none"})
	wantError(t, e, "")
	_, e = reconcile(w, reconcileArgs{Kind: "git", ID: "1", Repo: "none"})
	wantError(t, e, "")
}
func TestBatchScan(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	p := s.tree("1", "web")
	w := s.workspace("dev-1")
	var names []string
	for i := 0; i < 64; i++ {
		name := fmt.Sprintf("UI/%02d 文字.txt", i)
		names = append(names, name)
		write(t, filepath.Join(p, name), "test")
	}
	gitTest(t, p, "add", "UI")
	orig := w.gitOutput
	calls := 0
	w.gitOutput = func(c *exec.Cmd) ([]byte, error) {
		if gitArgs(c)[0] == "cat-file" {
			calls++
		}
		return orig(c)
	}
	in := commitArgs{ID: "1", Repo: "web", Files: names}
	got, e := inspectCommit(w, in)
	must(t, e)
	if calls != 2 || len(got.(Object)["files"].([]string)) != 64 {
		t.Fatal(calls, got)
	}
	for _, bad := range []string{"bogus", "blob blob 10\nxx", "blob blob -1\nx", "blob blob 1\nxy"} {
		_, _, e = readBatch([]byte(bad), "blob")
		wantError(t, e, "对象")
	}
	if nextStep(errors.New("ordinary")) != nil || nextStep(errors.New("PLAN_CHANGED xyz")) == nil {
		t.Fatal("bad recovery advice")
	}
	bad := interceptGit(t, w, 1, func(c *exec.Cmd) ([]byte, error) { return []byte("bad"), nil }, "cat-file")
	_, e = inspectCommit(bad, in)
	wantError(t, e, "对象")
	_, e = inspectCommit(rejectGit(t, w, 1, "cat-file"), in)
	wantError(t, e, errInterrupted.Error())
	write(t, filepath.Join(p, names[41]), sampleAssignment+"synthetic-batch-secret")
	gitTest(t, p, "add", "UI")
	a := commitArgs{ID: "1", Repo: "web", Staged: true}
	got, e = inspectCommit(w, a)
	wantError(t, e, "SECRET_REVIEW_REQUIRED")
	if !strings.Contains(got.(Object)["findings"].([]secretFinding)[0].File, "41") {
		t.Fatal(got)
	}
}
func TestReconcileInstanceOnly(t *testing.T) {
	s, w := instanceLab(t, "web")
	configureInstance(t, w, []string{"web"}, nil, 35544)
	a := reconcileArgs{Kind: "instance", Instance: "a"}
	_, e := reconcile(w, a)
	wantError(t, e, "已登记")
	s.create("1", "web")
	applyTargets(s, "start", instanceTarget("a", "1"))
	out, e := reconcile(s.workspace("lead"), a)
	must(t, e)
	if out.(Object)["matches"] != true {
		t.Fatal(out)
	}
	a.Confirm = true
	_, e = reconcile(w, a)
	wantError(t, e, "只读")
}
