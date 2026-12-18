package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepositoryValidationFailures(t *testing.T) {
	s := lab(t)
	repo := s.repo("original", "main")
	w := s.workspace("lead")
	r := repository{Path: "repos/original", Primary: "main", Base: "main"}
	for _, path := range []string{"../outside", "references/example", "worktrees/tasks", "artifacts/example", meta} {
		_, e := w.original(repository{Path: path}, false)
		wantError(t, e, "")
	}
	_, e := inspectRepo(w, inspectArgs{Path: "../outside"})
	wantError(t, e, "")
	bad := r
	bad.Path = "missing"
	wantError(t, w.validateRepo(&bad, false), "")
	bad = r
	bad.Primary = "refs/heads/main"
	wantError(t, w.validateRepo(&bad, false), "分支")
	bad = r
	bad.Base = "-option"
	wantError(t, w.validateRepo(&bad, false), "分支")
	other := s.file("repos/other")
	gitTest(t, s.dir, "init", "-q", "--separate-git-dir", s.file("other.git"), other)
	_, e = w.original(repository{Path: "repos/other"}, false)
	wantError(t, e, "需要原仓库")
	_, e = rejectGit(t, w, 1, "rev-parse", "--path-format=absolute", "--git-common-dir").original(r, false)
	wantError(t, e, errInterrupted.Error())
	// Both remotes are deliberately non-network paths in this temporary lab.
	gitTest(t, repo, "remote", "add", "origin", s.file("missing.git"))
	gitTest(t, repo, "remote", "add", "second", s.file("second.git"))
	wantError(t, w.validateRepo(&r, false), "请选择")
	r.Remote = "origin"
	wantError(t, w.validateRepo(&r, true), "ls-remote")
	gitTest(t, repo, "branch", "origin/main")
	g := w.git(repo)
	_, e = g.baseRef("origin/main")
	wantError(t, e, "歧义")
	for _, cmd := range []string{"remote", "rev-parse"} {
		_, e = rejectGit(t, w, 1, cmd).git(repo).baseRef("origin/main")
		wantError(t, e, errInterrupted.Error())
	}
	_, e = w.baseID("original", r, g, "-invalid")
	wantError(t, e, "分支")
	_, e = w.baseID("original", r, rejectGit(t, w, 1, "rev-parse", "--quiet", "--verify", "--end-of-options", "HEAD^{commit}").git(repo), "absent")
	wantError(t, e, errInterrupted.Error())
	bad = r
	bad.Primary = "next"
	for _, cmd := range [][]string{
		{"remote"}, {"symbolic-ref"}, {"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/heads/next^{commit}"},
		{"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/remotes/origin/next^{commit}"},
	} {
		wantError(t, rejectGit(t, w, 1, cmd...).validateRepo(&bad, false), errInterrupted.Error())
	}
	if gitTest(t, repo, "branch", "--show-current") != "main" || gitTest(t, repo, "status", "--porcelain") != "" {
		t.Fatal("validation changed the original checkout")
	}
}

func TestRepositoryInspectionFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	root := s.file("repos/web")
	for _, cmd := range [][]string{{"for-each-ref"}, {"worktree", "list"}, {"symbolic-ref"}, {"rev-parse", "--quiet", "--verify"}, {"status"}, {"remote"}} {
		_, e := rejectGit(t, w, 1, cmd...).git(root).inspect("")
		wantError(t, e, errInterrupted.Error())
	}
	_, e := w.git(root).inspect("not-registered")
	wantError(t, e, "未登记")
	_, e = doctor(rejectGit(t, w, 1, "--version"), empty{})
	wantError(t, e, errInterrupted.Error())
	for _, p := range []string{sessionsFile, "repositories.yaml", "tasks/1/task.yaml"} {
		brokenRecord(t, w, p, func() error { _, e := status(w, empty{}); return e })
	}
	for _, argv := range [][]string{{"status"}, {"rev-parse", "--quiet", "--verify", "--end-of-options", "HEAD^{commit}"}} {
		_, e = status(rejectGit(t, w, 1, argv...), empty{})
		wantError(t, e, errInterrupted.Error())
	}
	report := func() Object {
		t.Helper()
		out, e := status(w, empty{})
		must(t, e)
		return out.(Object)["repositories"].(Object)["web"].(Object)
	}
	gitTest(t, root, "switch", "-q", "-c", "feature")
	write(t, filepath.Join(root, "untracked.md"), "in progress")
	if report()["error"] == nil || gitTest(t, root, "branch", "--show-current") != "feature" {
		t.Fatal("status did not report branch drift")
	}
	gitTest(t, root, "switch", "-q", "main")
	catalog, e := w.catalog()
	must(t, e)
	repo := catalog.Repos["web"]
	repo.Base = "missing"
	catalog.Repos["web"] = repo
	must(t, w.save("repositories.yaml", catalog))
	if result := report(); result["warning"] == nil || result["dirty"] != true || content(t, filepath.Join(root, "untracked.md")) != "in progress" {
		t.Fatal(result)
	}
	missing := *w
	missing.Root = s.file("absent")
	_, e = planInit(&missing, initArgs{})
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	// Discovery must not follow a directory junction into an unrelated folder.
	elsewhere := t.TempDir()
	gitTest(t, elsewhere, "init", "-q")
	linkDir(t, elsewhere, s.file("shortcut"))
	v, e := planInit(w, initArgs{})
	must(t, e)
	if v.(Object)["repositories"].(map[string]Object)["shortcut"] != nil {
		t.Fatal("inspected an external repository")
	}
}
