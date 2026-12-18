package dm

import (
	"path/filepath"
	"testing"
)

func TestGitFlow(t *testing.T) {
	s := lab(t)
	dir := s.repo("web", "main")
	remote := s.file("remote.git")
	gitTest(t, s.dir, "init", "-q", "--bare", "-b", "main", remote)
	gitTest(t, dir, "remote", "add", "origin", remote)
	gitTest(t, dir, "push", "origin", "main")
	s.setup(Object{"web": Object{"path": "repos/web", "base": "origin/main"}})
	s.create("1", "web")
	work := s.tree("1", "web")
	write(t, filepath.Join(work, "feature.txt"), "feature")
	s.commit("1", "web", "feature.txt")
	other := s.file("other")
	gitTest(t, s.dir, "clone", "-q", remote, other)
	write(t, filepath.Join(other, "base.txt"), "second")
	gitTest(t, other, "add", ".")
	gitTest(t, other, "commit", "-qm", "update")
	gitTest(t, other, "push", "origin", "main")
	write(t, filepath.Join(work, "main.txt"), "partly staged")
	gitTest(t, work, "add", "main.txt")
	write(t, filepath.Join(work, "main.txt"), "more changes")
	write(t, filepath.Join(work, "new.txt"), "user content")
	write(t, filepath.Join(work, "secret.ignored"), "ignored file")
	s.fail("lead", "git fetch", Object{"repo": "web"})
	f := s.ok("lead", "git fetch", Object{"repo": "web", "confirm": true})
	if exists(filepath.Join(work, "base.txt")) {
		t.Fatal("fetch changed worktree")
	}
	args := Object{"id": "1", "repo": "web", "base_id": f["sha"], "confirm": true}
	s.fail("lead", "git sync", args)
	sync := s.ok("dev-1", "git sync", args)
	if sync["action"] != "rebase" || gitTest(t, work, "show", ":main.txt") != "partly staged" || content(t, filepath.Join(work, "main.txt")) != "more changes" || content(t, filepath.Join(work, "new.txt")) != "user content" || content(t, filepath.Join(work, "secret.ignored")) != "ignored file" {
		t.Fatal(sync)
	}
	if content(t, filepath.Join(work, "base.txt")) != "second" || gitTest(t, dir, "branch", "--show-current") != "main" {
		t.Fatal("base not updated")
	}
	push := Object{"id": "1", "repo": "web", "account": "mock"}
	plan := s.ok("dev-1", "git push", push)
	if gitTest(t, remote, "branch", "--list", "feat/1") != "" {
		t.Fatal("dry run pushed")
	}
	push["plan"] = plan["plan"]
	push["confirm"] = true
	result := s.ok("dev-1", "git push", push)
	if result["verified"] != gitTest(t, remote, "rev-parse", "refs/heads/feat/1") {
		t.Fatal("wrong receipt")
	}
	s.ok("lead", "git review", Object{"id": "1", "repo": "web", "platform": "github", "state": "open", "source_branch": "feat/1", "target_branch": "main", "head": result["verified"], "url": "https://example.invalid/project/pull/1", "evidence": "测试回执"})
	write(t, filepath.Join(other, "third.txt"), "third")
	gitTest(t, other, "add", ".")
	gitTest(t, other, "commit", "-qm", "third")
	gitTest(t, other, "push", "origin", "main")
	args["base_id"] = s.ok("lead", "git fetch", Object{"repo": "web", "confirm": true})["sha"]
	s.fail("dev-1", "git sync", args)
	args["strategy"] = "merge"
	s.ok("dev-1", "git sync", args)
}
