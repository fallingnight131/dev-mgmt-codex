package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRootRepository(t *testing.T) {
	s := lab(t)
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	write(t, s.file("app.txt"), "v1")
	gitTest(t, s.dir, "add", "app.txt")
	gitTest(t, s.dir, "commit", "-qm", "start")
	init := s.setup(Object{"app": Object{"path": "."}})
	if init["state"] != "configured" || gitTest(t, s.dir, "status", "--porcelain") != "" {
		t.Fatal(init)
	}
	gitTest(t, s.dir, "switch", "-c", "feat/existing")
	write(t, s.file("app.txt"), "v2")
	write(t, s.file("added.txt"), "untracked")
	s.ok("lead", "task adopt", Object{"id": "1", "title": "接管", "repositories": Object{"app": Object{"branch": "feat/existing"}}, "confirm": true})
	if content(t, filepath.Join(s.tree("1", "app"), "added.txt")) != "untracked" || content(t, s.file("app.txt")) != "v1" || !exists(s.file(meta+"/workspace.yaml")) {
		t.Fatal("root takeover")
	}
	if gitTest(t, s.dir, "status", "--porcelain") != "" {
		t.Fatal("root remains dirty")
	}
}
func TestUnbornSnapshotAndCommit(t *testing.T) {
	s := lab(t)
	p := s.file("repos/new")
	must(t, os.MkdirAll(p, 0700))
	gitTest(t, p, "init", "-q", "-b", "main")
	s.setup(Object{"new": Object{"path": "repos/new"}})
	s.create("first", "new")
	write(t, filepath.Join(s.tree("first", "new"), "welcome.txt"), "hello")
	s.files("new", "first")
	if content(t, s.preview("new", "welcome.txt")) != "hello" {
		t.Fatal("orphan preview")
	}
	s.commit("first", "new", "welcome.txt")
	s.files("new", "first")
	if gitTest(t, p, "branch", "--show-current") != "main" || gitTest(t, p, "for-each-ref", "refs/heads/main") != "" {
		t.Fatal("unintended initial commit")
	}
}
