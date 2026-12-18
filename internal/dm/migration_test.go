package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrationGuards(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "main")
	w := s.workspace("lead")
	j := journal{Moves: map[string]string{}}
	write(t, s.file("loose.md"), "loose")
	write(t, s.file("docs/exists.md"), "existing")
	write(t, s.file("artifacts/blocked"), "sentinel")
	for _, m := range []move{
		{"loose.md", "../escaped"}, {"loose.md", "worktrees/evil"}, {"repos", "repos/nested"},
		{"loose.md", "docs/exists.md"}, {"missing", "docs/new"}, {"repos/web/main.txt", "docs/main.txt"},
		{"repos", "references/all"}, {"loose.md", "artifacts/blocked/info"},
	} {
		if e := w.moveOne(m, &j); e == nil {
			t.Fatalf("unsafe move %v", m)
		}
	}
	for _, cmd := range []string{"ls-files", "rev-parse"} {
		v := rejectGit(t, w, 1, cmd)
		wantError(t, v.moveOne(move{"repos/web/main.txt", "docs/main.txt"}, &j), errInterrupted.Error())
	}
	v := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("not-absolute"), nil }, "rev-parse")
	wantError(t, v.moveOne(move{"loose.md", "docs/new.md"}, &j), "")
	bad := rejectRecord(t, w, journalFile, 1)
	wantError(t, bad.moveOne(move{"loose.md", "docs/new.md"}, &j), errInterrupted.Error())
	if content(t, s.file("loose.md")) != "loose" || content(t, s.file("docs/exists.md")) != "existing" || content(t, filepath.Join(p, "main.txt")) != "base\n" {
		t.Fatal("failed move changed a source or target")
	}
	write(t, filepath.Join(p, ".gitmodules"), "")
	wantError(t, w.moveOne(move{"repos/web", "references/repos/web"}, &j), "子模块")
	must(t, os.Remove(filepath.Join(p, ".gitmodules")))
	must(t, w.moveOne(move{"repos/web", "references/repos/web"}, &j))
	if gitTest(t, s.file("references/repos/web"), "show", "HEAD:main.txt") != "base" {
		t.Fatal("repository contents changed")
	}
}

func attemptInit(w *workspace, a initArgs) (any, error) {
	a.Mode = organizeMode
	// Take a new read-only snapshot without consuming the fault that
	// the caller intends to inject during execution.
	probe, err := openWorkspace(w.Root, w.Actor)
	if err != nil {
		return nil, err
	}
	plan, err := probe.reviewInit(a)
	if err != nil {
		return nil, err
	}
	a.Plan = plan.Plan
	return applyInit(w, a)
}

func TestInitUnsafePaths(t *testing.T) {
	for _, tc := range []struct{ path, kind string }{
		{"repos", "file"}, {"references", "link"}, {meta + "/services.yaml", "dir"},
		{"docs", "link"}, {"docs", "file"}, {docIndexPath, "dir"}, {docIndexPath, "link"},
		{meta + "/services.yaml", "link"}, {"AGENTS.md", "link"}, {meta + "/local", "link"},
		{".git", "file"}, {".git/info/exclude", "dir"}, {".git/info", "link"},
	} {
		t.Run(tc.path+" "+tc.kind, func(t *testing.T) {
			s := lab(t)
			w := s.workspace("lead")
			if strings.HasPrefix(tc.path, ".git/") {
				gitTest(t, s.dir, "init", "-q", "-b", "main")
				must(t, os.Rename(s.file(".git/info"), s.file("original-info")))
			}
			p := s.file(tc.path)
			outside := t.TempDir()
			switch tc.kind {
			case "dir":
				must(t, os.MkdirAll(p, 0700))
			case "file":
				write(t, p, "blocked")
			case "link":
				linkDir(t, outside, p)
			}
			_, e := attemptInit(w, initArgs{Confirm: true})
			wantError(t, e, "")
			if files, e := os.ReadDir(outside); e != nil || len(files) > 0 {
				t.Fatal("followed external path")
			}
			if tc.kind == "file" && content(t, p) != "blocked" {
				t.Fatal("replaced user file")
			}
		})
	}
}
func TestInitConstraints(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	a := initArgs{Confirm: true}
	_, e := attemptInit(w, initArgs{})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	_, e = attemptInit(s.workspace(""), a)
	wantError(t, e, "--session")
	for _, name := range []string{journalFile, sessionsFile, "repositories.yaml"} {
		_, e = attemptInit(rejectRecord(t, w, name, 1), a)
		wantError(t, e, errInterrupted.Error())
	}
	for _, name := range []string{journalFile, "workspace.yaml", "repositories.yaml"} {
		brokenRecord(t, w, name, func() error { _, e := attemptInit(w, a); return e })
	}
	_, e = attemptInit(s.workspace("stranger"), a)
	wantError(t, e, "职责")
	for _, in := range []initArgs{
		{Identity: "no-such-id"}, {Ops: "lead"},
		{Catalog: catalog{References: map[string]reference{"../ref": {}}}},
		{Catalog: catalog{References: map[string]reference{"ref": {Access: "write"}}}},
		{Catalog: catalog{Repos: map[string]repository{"../unsafe": {}}}},
		{Catalog: catalog{Repos: map[string]repository{"both": {}}, References: map[string]reference{"both": {}}}},
	} {
		in.Confirm = true
		if _, e := attemptInit(w, in); e == nil {
			t.Fatal("invalid config accepted", in)
		}
	}
	p := s.repo("repo", "main")
	a.Catalog = catalog{Repos: map[string]repository{"repo": {Path: "repos/repo"}}, References: map[string]reference{"other": {Path: "../existing"}}}
	for range 2 {
		_, e = attemptInit(w, a)
		must(t, e)
	}
	cat, e := w.catalog()
	must(t, e)
	if cat.References["other"].Access != "read-only" {
		t.Fatal("reference writable")
	}
	for _, tc := range []struct {
		cmd string
		n   int
	}{{"status", 1}, {"symbolic-ref", 1}, {"symbolic-ref", 2}, {"rev-parse", 4}} {
		_, e = attemptInit(rejectGit(t, w, tc.n, tc.cmd), a)
		wantError(t, e, errInterrupted.Error())
		if gitTest(t, p, "branch", "--show-current") != "main" {
			t.Fatal("unexpected switch")
		}
	}
	a.Catalog.Repos["repo"] = repository{Path: "repos/other"}
	_, e = attemptInit(w, a)
	wantError(t, e, "单独迁移")
}

func TestPrimaryBranchRecovery(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "topic")
	w := s.workspace("lead")
	g := w.git(p)
	r := repository{Primary: "main", Path: "repos/web", Remote: "origin"}
	gitTest(t, p, "remote", "add", "origin", p)
	wantError(t, w.validateRepo(&r, false), "缺少主分支")
	wantError(t, switchPrimary(g, r), "")
	gitTest(t, p, "update-ref", "refs/remotes/origin/main", "HEAD")
	must(t, w.validateRepo(&r, false))
	for _, args := range [][]string{{"symbolic-ref"}, {"rev-parse", "--absolute-git-dir"}, {"status"}, {"rev-parse", "--quiet"}} {
		wantError(t, switchPrimary(rejectGit(t, w, 1, args...).git(p), r), errInterrupted.Error())
	}
	write(t, filepath.Join(p, "main.txt"), "unfinished")
	wantError(t, switchPrimary(g, r), "未完成")
	if content(t, filepath.Join(p, "main.txt")) != "unfinished" {
		t.Fatal("lost edit")
	}
	write(t, filepath.Join(p, "main.txt"), "base\n")
	must(t, switchPrimary(g, r))
	if gitTest(t, p, "branch", "--show-current") != "main" {
		t.Fatal("did not materialize tracked base")
	}
}
func TestExistingProjectRules(t *testing.T) {
	s := lab(t)
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	write(t, s.file("AGENTS.md"), "do not edit")
	gitTest(t, s.dir, "add", "AGENTS.md")
	w := s.workspace("lead")
	wantError(t, rejectGit(t, w, 1, "ls-files").seedInstructions(), errInterrupted.Error())
	must(t, w.seedInstructions())
	if content(t, s.file("AGENTS.md")) != "do not edit" {
		t.Fatal("tracked rules replaced")
	}
	write(t, s.file("broken/.git"), "no repository")
	wplan := s.ok("lead", "init plan", nil)
	if wplan["repositories"].(Object)["broken"].(Object)["error"] == nil {
		t.Fatal("missing damaged checkout warning")
	}
}
