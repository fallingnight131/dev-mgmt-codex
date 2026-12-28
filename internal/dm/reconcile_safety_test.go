package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestObserveFailureDoesNotGrantAccess(t *testing.T) {
	s, _, _ := remoteSandbox(t)
	p := s.tree("1", "web")
	w := s.workspace("lead")
	a := reconcileArgs{Kind: "git", ID: "1", Repo: "web"}
	check := func(x *workspace) {
		t.Helper()
		if _, e := reconcile(x, a); e == nil {
			t.Fatal("invalid observation", a)
		}
	}
	check(s.workspace("unknown"))
	check(rejectGit(t, w, 1, "status"))
	check(interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("??\x00"), nil }, "status"))
	a.Kind = "push"
	check(rejectGit(t, w, 1, "ls-remote"))
	a.Kind = "commit"
	check(rejectGit(t, w, 1, "show", "-s"))
	a.Identity = "missing"
	check(w)
	a.Identity = ""
	a.Confirm = true
	must(t, w.save(nativeState("1", "web"), Object{"id": "pending"}))
	check(w)
	must(t, os.Remove(s.file(meta+"/"+nativeState("1", "web"))))
	gitTest(t, p, "config", "user.name", "Tester")
	gitTest(t, p, "config", "user.email", "test@example.invalid")
	head := changeCommit(t, p, "another", "v")
	a.Confirm = false
	check(rejectGit(t, w, 1, "diff", "--raw"))
	path := "tasks/1/commits/web/" + head + ".yaml"
	brokenRecord(t, w, path, func() error { _, e := reconcile(w, a); return e })
	must(t, w.save(path, Object{"commit": "bad"}))
	check(w)
	must(t, os.Remove(s.file(meta+"/"+path)))
	gitTest(t, p, "commit", "--allow-empty", "-qm", "empty")
	check(w)
	gitTest(t, p, "switch", "-qc", "temporary-side")
	changeCommit(t, p, "side", "unrelated")
	gitTest(t, p, "switch", "-q", "feat/1")
	gitTest(t, p, "merge", "--no-ff", "-qm", "merge", "temporary-side")
	check(w)
	if exists(s.file(meta + "/" + path)) {
		t.Fatal("unverified receipt")
	}
}
func TestCandidateObjectFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("lead")
	dir := s.file("repos/web")
	g := w.git(dir)
	head := gitTest(t, dir, "rev-parse", "HEAD")
	files, e := g.scanTree("", head, newCommitScan("", commitArgs{}, nil))
	must(t, e)
	if len(files) < 1 {
		t.Fatal("missing root entry")
	}
	_, e = rejectGit(t, w, 1, "hash-object").git(dir).delta("", head)
	if e == nil {
		t.Fatal("hash failure")
	}
	fixture := sampleAssignment + "value-for-tests"
	write(t, filepath.Join(dir, "x"), fixture)
	gitTest(t, dir, "add", "x")
	first := gitTest(t, dir, "write-tree")
	failScan := func(g git, tree string) {
		t.Helper()
		if _, e := g.scanTree(head, tree, newCommitScan(head, commitArgs{}, nil)); e == nil {
			t.Fatal("scan should have failed")
		}
	}
	failScan(rejectGit(t, w, 1, "ls-tree").git(dir), first)
	write(t, filepath.Join(dir, "y"), "plain text")
	gitTest(t, dir, "add", "y")
	both := gitTest(t, dir, "write-tree")
	failScan(rejectGit(t, w, 1, "ls-tree").git(dir), both)
	if e = rejectGit(t, w, 2, "diff").git(dir).protectPartial(head, first, both, []string{"x"}); e == nil {
		t.Fatal("unknown partial changes")
	}
	failScan(interceptGit(t, w, 1, func(c *exec.Cmd) ([]byte, error) { data, e := w.gitOutput(c); return append(data, '!'), e }, "cat-file", "--batch").git(dir), both)
	failScan(interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) {
		return []byte(":100644 100644 " + head + " " + head + " M\x00../outside\x00"), nil
	}, "diff").git(dir), both)
	if _, e = g.checkedSource(head, "x", filepath.Join(dir, "x")); e == nil {
		t.Fatal("no review context")
	}
	g.reviews = &reviewedMatches{w: w, path: "local/tmp/unknown.yaml"}
	if _, e = g.checkedSource(head, "x", dir); e == nil {
		t.Fatal("not a regular file")
	}
	g.output = rejectGit(t, w, 1, "ls-tree").gitOutput
	if _, e = g.checkedSource(head, "x", filepath.Join(dir, "x")); e == nil || strings.Contains(e.Error(), fixture) {
		t.Fatal("check failed or exposed value", e)
	}
}
