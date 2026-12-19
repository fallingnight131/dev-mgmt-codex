package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These regression cases exercise the pre-0.2 opt-in integration list.
func useLegacySelection(s sandbox) {
	s.t.Helper()
	p := s.file(meta + "/workspace.yaml")
	legacy := strings.NewReplacer("auto_include_new_tasks: false", "auto_include_new_tasks: true", "environment: instance", "environment: preview")
	write(s.t, p, legacy.Replace(content(s.t, p)))
}
func (s sandbox) preview(id, name string) string {
	return s.file("worktrees/preview/" + id + "/" + name)
}
func (s sandbox) refresh() Object { s.t.Helper(); return s.ok("ops", "preview refresh", nil) }
func TestPreview(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	useLegacySelection(s)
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
	v := s.refresh()
	if v["status"] != "updated" {
		t.Fatal(v)
	}
	if content(t, s.preview("web", "main.txt")) != "manual\n" || content(t, s.preview("web", "new file 中文.txt")) != "user" || exists(s.preview("web", ".env")) || exists(s.preview("web", "debug.ignored")) {
		t.Fatal("incorrect snapshot")
	}
	if gitTest(t, dir, "write-tree") != idx || gitTest(t, dir, "show", ":main.txt") != "staged" {
		t.Fatal("staging modified")
	}
	if v := s.refresh(); v["status"] != "unchanged" {
		t.Fatal(v)
	}
	s.ok("lead", "preview select", Object{"tasks": []string{}, "confirm": true})
	s.refresh()
	if content(t, s.preview("web", "main.txt")) != "base\n" || exists(s.preview("web", "new file 中文.txt")) {
		t.Fatal("stale content")
	}
	s.ok("lead", "preview select", Object{"tasks": []string{"1"}, "confirm": true})
	s.refresh()
	must(t, os.Remove(filepath.Join(dir, "new file 中文.txt")))
	write(t, src, "newest\n")
	s.refresh()
	if content(t, s.preview("web", "main.txt")) != "newest\n" || exists(s.preview("web", "new file 中文.txt")) {
		t.Fatal("old version retained")
	}
	write(t, s.preview("web", "main.txt"), "manual preview edit\n")
	s.fail("ops", "preview refresh", nil)
	if content(t, s.preview("web", "main.txt")) != "manual preview edit\n" {
		t.Fatal("overwrote dirty preview")
	}
}
func TestPreviewConflict(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	useLegacySelection(s)
	s.create("1", "web")
	s.create("2", "web", "api")
	s.create("3", "api")
	a, b, c, d := s.tree("1", "web"), s.tree("2", "web"), s.tree("2", "api"), s.tree("3", "api")
	write(t, filepath.Join(a, "main.txt"), "first\n")
	write(t, filepath.Join(b, "extra.txt"), "v1\n")
	write(t, filepath.Join(c, "api.txt"), "v1\n")
	write(t, filepath.Join(d, "other.txt"), "v1\n")
	s.refresh()
	write(t, filepath.Join(b, "main.txt"), "second\n")
	write(t, filepath.Join(c, "api.txt"), "v2\n")
	write(t, filepath.Join(d, "other.txt"), "v2\n")
	v := s.refresh()
	if v["status"] != "fallback" || len(v["conflicts"].([]any)) != 1 {
		t.Fatal(v)
	}
	if content(t, s.preview("web", "main.txt")) != "first\n" || content(t, s.preview("api", "api.txt")) != "v1\n" || content(t, s.preview("api", "other.txt")) != "v2\n" {
		t.Fatal("fallback failed")
	}
	write(t, filepath.Join(b, "main.txt"), "base\n")
	if v := s.refresh(); v["status"] != "updated" {
		t.Fatal(v)
	}
	if content(t, s.preview("api", "api.txt")) != "v2\n" {
		t.Fatal("failed to recover")
	}
}
