package dm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestRootPreflightFailures(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	s.fail("lead", "init recover", Object{"confirm": true, "plan": "absent"})
	if exists(s.file(meta)) {
		t.Fatal("invalid recovery created metadata")
	}
	_, e := w.planRoot("../unsafe", catalog{}, nil)
	wantError(t, e, "")
	for _, cmd := range [][]string{
		{"rev-parse", "--absolute-git-dir"}, {"config"}, {"ls-files", "-z"}, {"ls-files", "--stage"}, {"status"}, {"worktree", "list"},
	} {
		v := rejectGit(t, w, 1, cmd...)
		_, e = v.planRoot("web", catalog{}, nil)
		wantError(t, e, errInterrupted.Error())
	}
	for _, check := range []struct {
		command         []string
		output, problem string
	}{
		{[]string{"config"}, "other", "core.worktree"},
		{[]string{"ls-files", "--stage"}, "160000 abc 0\tlib\x00", "子模块"},
		{[]string{"status"}, "?? ../escape\x00", "相对路径"},
		{[]string{"status"}, "?? src\x00", "非常规改动"},
	} {
		v := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte(check.output), nil }, check.command...)
		_, e = v.planRoot("web", catalog{}, nil)
		wantError(t, e, check.problem)
	}
	brokenRecord(t, w, acceptanceFile, func() error { _, err := w.planRoot("web", catalog{}, nil); return err })
	brokenRecord(t, w, rootCheckpoint, func() error {
		_, e := w.reviewInit(initArgs{})
		wantError(t, e, "配置")
		_, e = recoverRoot(w, recoverRootArgs{Confirm: true})
		wantError(t, e, "配置")
		_, e = planInit(w, initArgs{})
		return e
	})
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{ID: "busy"}}))
	_, e = w.planRoot("web", catalog{}, nil)
	wantError(t, e, "验收")
	if !exists(s.file(".git")) || exists(s.file("repos")) {
		t.Fatal("preflight changed checkout")
	}
}

func TestRootPreserveBoundaries(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	gitTest(t, s.dir, "rm", "-q", "AGENTS.md")
	gitTest(t, s.dir, "commit", "-qm", "use local navigation")
	write(t, s.file("AGENTS.md"), instructions)
	write(t, s.file("docs/guide.md"), "part of the project")
	gitTest(t, s.dir, "add", "docs/guide.md")
	write(t, s.file("SECRETS/opaque"), "not part of the repo")
	write(t, s.file("neighbors/sibling/doc"), "other project")
	write(t, s.file("notes/manual.md"), "local")
	write(t, s.file("REF-MATERIAL/index.md"), "local")
	write(t, s.file("pending.txt"), "pending")
	c := catalog{
		Repos:      map[string]repository{"web": {Path: "."}, "other": {Path: "neighbors/sibling"}},
		References: map[string]reference{"local": {Path: "notes"}, "absolute": {Path: s.file("REF-MATERIAL")}, "elsewhere": {Path: t.TempDir()}},
	}
	l, e := w.planRoot("web", c, nil)
	must(t, e)
	for _, name := range []string{"AGENTS.md", "SECRETS", "neighbors", "notes", "REF-MATERIAL"} {
		if !slices.Contains(l.Keep, name) || slices.Contains(l.Entries, name) {
			t.Fatal(name, l)
		}
	}
	if !slices.Contains(l.Entries, "docs") {
		t.Fatal(l)
	}
	c.References["invalid"] = reference{Path: ".git"}
	_, e = w.planRoot("web", c, nil)
	wantError(t, e, "参考路径")
	delete(c.References, "invalid")
	write(t, s.file("child/.git/placeholder"), "unregistered")
	_, e = w.planRoot("web", c, nil)
	wantError(t, e, "root_keep")
	l, e = w.planRoot("web", c, []string{"child"})
	must(t, e)
	must(t, w.relocateRoot(*l))
	if content(t, s.file("repos/web/docs/guide.md")) != "part of the project" || content(t, s.file("AGENTS.md")) != instructions || content(t, s.file("child/.git/placeholder")) != "unregistered" {
		t.Fatal("repository boundaries changed")
	}
}

func TestRootPointerGuards(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	_, e := w.planRoot("web", catalog{}, nil)
	wantError(t, e, "")
	write(t, s.file(".git"), "gitdir: outside")
	wantError(t, plainGitEntry(s.dir, true), "主检出")
	wantError(t, w.verifyRoot(s.dir, rootLayout{}), "主检出")
	s, _ = rootLab(t)
	w = s.workspace("lead")
	wantError(t, plainGitEntry(s.dir, false), "主检出")
	bad := s.file(".git/worktrees/test/gitdir")
	must(t, os.MkdirAll(filepath.Dir(bad), 0700))
	_, e = w.rootLinks(s.dir)
	wantError(t, e, "")
	for _, ptr := range []string{"relative/.git", filepath.Join(t.TempDir(), ".git"), s.file("missing/.git"), s.file("src/.git")} {
		write(t, bad, ptr+"\n")
		_, e = w.rootLinks(s.dir)
		wantError(t, e, "")
	}
	_, e = w.planRoot("web", catalog{}, nil)
	wantError(t, e, "")
	wantError(t, w.verifyRoot(s.dir, rootLayout{}), "")
	linked := lab(t)
	linkDir(t, t.TempDir(), linked.file(".git/worktrees"))
	_, e = linked.workspace("lead").rootLinks(linked.dir)
	wantError(t, e, "链接")
	linked = lab(t)
	linkDir(t, t.TempDir(), linked.file(".git/worktrees/fake"))
	_, e = linked.workspace("lead").rootLinks(linked.dir)
	wantError(t, e, "链接")
}

func TestRootRepairFailure(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	name := ".worktrees/review"
	gitTest(t, s.dir, "worktree", "add", "--detach", "-q", s.file(name), "main")
	write(t, s.file(name+"/draft"), "external edits")
	pointer := s.file(name + "/.git")
	correct := content(t, pointer)
	write(t, pointer, "gitdir: "+s.file(".git/worktrees/other")+"\n")
	_, err := w.rootLinks(w.Root)
	wantError(t, err, "双向指针")
	write(t, pointer, correct)
	_, e := rejectGit(t, w, 2, "rev-parse", "--absolute-git-dir").planRoot("web", catalog{}, nil)
	wantError(t, e, errInterrupted.Error())
	_, e = rejectGit(t, w, 1, "rev-parse", "--path-format=absolute", "--git-common-dir").planRoot("web", catalog{}, nil)
	wantError(t, e, "不匹配")
	layout, e := w.planRoot("web", catalog{}, nil)
	must(t, e)
	bad := *layout
	bad.Linked = nil
	wantError(t, w.verifyRoot(s.dir, bad), "清单变化")
	bad = *layout
	bad.Digest = "changed"
	wantError(t, w.verifyRoot(s.dir, bad), "本地改动")
	for _, cmd := range [][]string{{"ls-files", "--stage"}, {"rev-parse", "--show-toplevel"}} {
		wantError(t, rejectGit(t, w, 1, cmd...).verifyRoot(s.dir, *layout), errInterrupted.Error())
	}
	wantError(t, rejectGit(t, w, 1, "rev-parse", "--path-format=absolute", "--git-common-dir").verifyRoot(s.dir, *layout), "不匹配")
	e = rejectGit(t, w, 1, "worktree", "repair").relocateRoot(*layout)
	wantError(t, e, "已恢复")
	if !errors.Is(e, errInterrupted) || content(t, s.file(name+"/draft")) != "external edits" || !samePath(gitTest(t, s.file(name), "rev-parse", "--path-format=absolute", "--git-common-dir"), s.file(".git")) {
		t.Fatal("checkout not restored", e)
	}
}
