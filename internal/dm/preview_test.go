package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func (s sandbox) preview(id, name string) string {
	return s.file("worktrees/integration/release/" + id + "/" + name)
}
func (s sandbox) files(repo string, ids ...string) version {
	s.t.Helper()
	t := instanceTarget("release", ids...)
	t.FilesOnly = []string{repo}
	applyTargets(s, "start", t)
	live, err := s.workspace("ops").instances()
	must(s.t, err)
	return live["release"].Run.Code
}
func TestPreview(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	src := filepath.Join(dir, "main.txt")
	write(t, src, "staged\n")
	gitTest(t, dir, "add", "main.txt")
	idx := gitTest(t, dir, "write-tree")
	write(t, src, "manual\n")
	write(t, filepath.Join(dir, "new file 中文.txt"), "user")
	write(t, filepath.Join(dir, ".env"), "local = 2")
	write(t, filepath.Join(dir, "debug.ignored"), "ignored")
	v := s.files("web", "1")
	if v.ID == "" {
		t.Fatal(v)
	}
	if content(t, s.preview("web", "main.txt")) != "manual\n" || content(t, s.preview("web", "new file 中文.txt")) != "user" || exists(s.preview("web", ".env")) || exists(s.preview("web", "debug.ignored")) {
		t.Fatal("incorrect snapshot")
	}
	if gitTest(t, dir, "write-tree") != idx || gitTest(t, dir, "show", ":main.txt") != "staged" {
		t.Fatal("staging modified")
	}
	if s.files("web", "1").ID != v.ID {
		t.Fatal(v)
	}
	applyTargets(s, "stop", runTarget{ID: "release"})
	applyTargets(s, "start", runTarget{ID: "release", Source: runSource{Kind: "baseline"}, FilesOnly: []string{"web"}})
	if content(t, s.preview("web", "main.txt")) != "base\n" || exists(s.preview("web", "new file 中文.txt")) {
		t.Fatal("stale content")
	}
	applyTargets(s, "stop", runTarget{ID: "release"})
	s.files("web", "1")
	must(t, os.Remove(filepath.Join(dir, "new file 中文.txt")))
	write(t, src, "newest\n")
	s.files("web", "1")
	if content(t, s.preview("web", "main.txt")) != "newest\n" || exists(s.preview("web", "new file 中文.txt")) {
		t.Fatal("old version retained")
	}
	write(t, s.preview("web", "main.txt"), "manual preview edit\n")
	write(t, src, "another change")
	s.fail("ops", "ops plan", Object{"action": "update", "targets": []runTarget{{ID: "release"}}})
	if content(t, s.preview("web", "main.txt")) != "manual preview edit\n" {
		t.Fatal("overwrote dirty preview")
	}
}
func TestPreviewConflict(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1", "web")
	s.create("2", "web", "api")
	s.create("3", "api")
	a, b, c, d := s.tree("1", "web"), s.tree("2", "web"), s.tree("2", "api"), s.tree("3", "api")
	write(t, filepath.Join(a, "main.txt"), "first\n")
	write(t, filepath.Join(b, "extra.txt"), "v1\n")
	write(t, filepath.Join(c, "api.txt"), "v1\n")
	write(t, filepath.Join(d, "other.txt"), "v1\n")
	target := instanceTarget("release", "1", "2", "3")
	target.FilesOnly = []string{"web", "api"}
	applyTargets(s, "start", target)
	write(t, filepath.Join(b, "main.txt"), "second\n")
	write(t, filepath.Join(c, "api.txt"), "v2\n")
	write(t, filepath.Join(d, "other.txt"), "v2\n")
	s.fail("ops", "ops plan", Object{"action": "update", "targets": []runTarget{{ID: "release"}}})
	if content(t, s.preview("web", "main.txt")) != "first\n" || content(t, s.preview("api", "api.txt")) != "v1\n" || content(t, s.preview("api", "other.txt")) != "v1\n" {
		t.Fatal("conflict partially published")
	}
	write(t, filepath.Join(b, "main.txt"), "base\n")
	applyTargets(s, "update", runTarget{ID: "release"})
	if content(t, s.preview("api", "api.txt")) != "v2\n" {
		t.Fatal("failed to recover")
	}
}
