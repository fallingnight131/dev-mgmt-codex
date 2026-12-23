package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func commitRequest() commitArgs {
	return commitArgs{ID: "1", Repo: "web", Title: "fix(web): 核对正文", Body: "仅提交选择的文件", Verification: "已核对正文中的差异符合预期", Files: []string{"main.txt"}}
}
func TestCommitRefusals(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("dev-1")
	p := s.tree("1", "web")
	head := gitTest(t, p, "rev-parse", "HEAD")
	before := gitTest(t, p, "write-tree")
	write(t, filepath.Join(p, "unsafe.txt"), sampleAssignment+"test-placeholder")
	in := commitRequest()
	_, e := gitCommit(w, commitArgs{})
	wantError(t, e, "")
	_, _, e = w.writer("1", "web", "unknown")
	wantError(t, e, "提交身份")
	for _, cmd := range []string{"var", "ls-files"} {
		_, _, e = rejectGit(t, w, 1, cmd).writer("1", "web", "")
		wantError(t, e, errInterrupted.Error())
	}
	name := recoveryName("1", "web")
	brokenRecord(t, w, name, func() error { _, _, e := w.writer("1", "web", ""); return e })
	must(t, w.save(name, recovery{Phase: "saving"}))
	_, _, e = w.writer("1", "web", "")
	wantError(t, e, "恢复")
	must(t, w.save(name, recovery{Phase: "verified"}))
	in.Review = textCommitReview(t, w, in.ID, in.Repo, "main.txt", false)
	for _, bad := range []func(*commitArgs){
		func(a *commitArgs) { a.Staged = true }, func(a *commitArgs) { a.Title = "invalid" },
		func(a *commitArgs) { a.Title, a.Language = "fix(web): English", "zh-CN" }, func(a *commitArgs) { a.Verification = "" },
		func(a *commitArgs) { a.Files = []string{"../outside"} }, func(a *commitArgs) { a.Files = []string{"unsafe.txt"} },
		func(a *commitArgs) { a.Files = []string{"main.txt", "main.txt"} }, func(a *commitArgs) { a.Files = []string{"missing"} },
	} {
		check := in
		bad(&check)
		_, e := gitCommit(w, check)
		wantError(t, e, "")
	}
	_, e = gitCommit(w, in)
	wantError(t, e, "没有可提交")
	cat, e := w.catalog()
	must(t, e)
	repo := cat.Repos["web"]
	repo.Overrides = map[string]map[string]any{"commit": {"language": "en", "require_body": false, "format": "short"}}
	cat.Repos["web"] = repo
	must(t, w.save("repositories.yaml", cat))
	write(t, filepath.Join(p, "main.txt"), "modified")
	in.Title = "custom"
	in.Body = ""
	in.Review = textCommitReview(t, w, in.ID, in.Repo, "main.txt", false)
	_, e = gitCommit(w, in)
	must(t, e)
	for _, tc := range []struct {
		n      int
		prefix []string
	}{
		{1, []string{"rev-parse", "--quiet"}}, {1, []string{"write-tree"}}, {1, []string{"read-tree"}},
		{1, []string{"ls-files", "--stage"}}, {2, []string{"ls-files", "--stage"}}, {1, []string{"diff", "--cached"}},
	} {
		_, e = gitCommit(rejectGit(t, w, tc.n, tc.prefix...), in)
		wantError(t, e, errInterrupted.Error())
	}
	plan, e := gitCommit(w, in)
	must(t, e)
	in.Plan = plan.(Object)["plan"].(string)
	in.Confirm = true
	_, e = gitCommit(rejectGit(t, w, 1, "commit"), in)
	wantError(t, e, errInterrupted.Error())
	if gitTest(t, p, "rev-parse", "HEAD") != head || gitTest(t, p, "write-tree") != before || content(t, filepath.Join(p, "main.txt")) != "modified" {
		t.Fatal("failed commit changed original state")
	}
	if leftovers, e := os.ReadDir(s.file(meta + "/cache")); e != nil || len(leftovers) != 0 {
		t.Fatal("temporary index left behind", leftovers)
	}
}
func TestReviewStagedObjects(t *testing.T) {
	s := lab(t)
	p := s.repo("app", "main")
	g := at(p)
	w := s.workspace("lead")
	head := gitTest(t, p, "rev-parse", "HEAD")
	stage := func(path, content string) {
		write(t, filepath.Join(p, path), content)
		gitTest(t, p, "add", "--", path)
	}
	stage("main.txt", sampleAssignment+"placeholder")
	write(t, filepath.Join(p, "main.txt"), "redacted")
	check := func(g git, base string) ([]string, string, error) {
		scan := newCommitScan(base, commitArgs{}, nil)
		names, tree, err := g.intendedFiles(base, scan)
		if err == nil {
			err = scan.check(nil, true)
		}
		return names, tree, err
	}
	_, _, e := check(g, head)
	wantError(t, e, "秘密")
	gitTest(t, p, "add", "main.txt")
	for _, cmd := range []string{"diff", "ls-files", "cat-file"} {
		_, _, e = check(rejectGit(t, w, 1, cmd).git(p), head)
		wantError(t, e, errInterrupted.Error())
	}
	_, _, e = check(g, "changed")
	wantError(t, e, "分支已变化")
	fakePath := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("../x\x00"), nil }, "diff")
	_, _, e = check(fakePath.git(p), head)
	wantError(t, e, "相对路径")
	gitTest(t, p, "rm", "-f", "main.txt")
	names, _, e := check(g, head)
	must(t, e)
	if len(names) != 1 || names[0] != "main.txt" {
		t.Fatal("missing staged delete")
	}
	gitTest(t, p, "update-index", "--add", "--cacheinfo", "160000,"+head+",nested")
	_, _, e = check(g, head)
	wantError(t, e, "特殊")
	stage(".env", "local-only")
	_, _, e = check(g, head)
	wantError(t, e, "敏感")
}
func TestPostCommitFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("dev-1")
	p := s.tree("1", "web")
	write(t, filepath.Join(p, "user.txt"), "staged elsewhere")
	gitTest(t, p, "add", "user.txt")
	write(t, filepath.Join(p, "user.txt"), "not in index")
	for _, tc := range []struct{ op, reason string }{
		{"head", errInterrupted.Error()}, {"show", "禁止继续推送"}, {"index", "原暂存区"},
		{"restore", errInterrupted.Error()}, {"receipt", errInterrupted.Error()}, {"snapshot", ""},
	} {
		t.Run(tc.op, func(t *testing.T) {
			in := commitRequest()
			write(t, filepath.Join(p, "main.txt"), tc.op)
			in.Review = textCommitReview(t, w, in.ID, in.Repo, "main.txt", false)
			plan, e := gitCommit(w, in)
			must(t, e)
			in.Plan = plan.(Object)["plan"].(string)
			in.Confirm = true
			v := w
			switch tc.op {
			case "head":
				v = rejectGit(t, w, 3, "rev-parse", "--quiet")
			case "index":
				v = rejectGit(t, w, 3, "write-tree")
			case "receipt":
				v = rejectRecord(t, w, "/commits/", 1)
			case "snapshot":
				v = rejectRecord(t, w, "changes.yaml", 1)
			default:
				v = rejectGit(t, w, 1, tc.op)
			}
			got, e := gitCommit(v, in)
			if tc.reason != "" {
				wantError(t, e, tc.reason)
			} else {
				must(t, e)
				if !strings.Contains(got.(Object)["snapshot_error"].(string), errInterrupted.Error()) {
					t.Fatal("missing secondary failure")
				}
			}
			if gitTest(t, p, "show", "HEAD:main.txt") != tc.op || gitTest(t, p, "show", ":user.txt") != "staged elsewhere" || content(t, filepath.Join(p, "user.txt")) != "not in index" {
				t.Fatal("unrelated data changed")
			}
			// Simulate the user's reconciliation of that one path, never the other staged file.
			gitTest(t, p, "restore", "--staged", "--source=HEAD", "--", "main.txt")
		})
	}
}
