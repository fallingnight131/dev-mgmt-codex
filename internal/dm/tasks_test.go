package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func (s sandbox) bind(actor, id string) {
	s.t.Helper()
	s.ok("lead", "session bind", Object{"session": Object{"id": actor, "role": "development", "task": id}, "confirm": true})
}
func (s sandbox) confirmTask(proposal Object, id, owner string) Object {
	s.t.Helper()
	p := s.ok("lead", "task plan", proposal)
	proposal["plan"], proposal["repositories"] = p["plan"], p["repositories"]
	for _, r := range p["repositories"].(Object) {
		r.(Object)["base_choice"] = "recommended"
	}
	proposal["id"], proposal["owner"], proposal["confirm"] = id, owner, true
	return proposal
}

func (s sandbox) create(id string, repos ...string) Object {
	s.t.Helper()
	rs := Object{}
	for _, name := range repos {
		rs[name] = Object{"branch": "feat/" + id}
	}
	a := s.confirmTask(Object{"title": "开发任务 " + id, "repositories": rs}, id, "dev-"+id)
	s.bind("dev-"+id, id)
	return s.ok("lead", "task create", a)
}
func (s sandbox) tree(id, name string) string { return s.file("worktrees/tasks/" + id + "/" + name) }
func setupRepos(s sandbox, names ...string) {
	s.t.Helper()
	repos := Object{}
	for _, id := range names {
		s.repo(id, "main")
		repos[id] = Object{"path": "repos/" + id}
	}
	s.setup(repos)
}
func TestCrossRepo(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1001", "web", "api")
	for _, n := range []string{"web", "api"} {
		if got := gitTest(t, s.tree("1001", n), "branch", "--show-current"); got != "feat/1001" {
			t.Fatal(got)
		}
		if got := gitTest(t, s.file("repos/"+n), "branch", "--show-current"); got != "main" {
			t.Fatal(got)
		}
	}
	attach := Object{"id": "1001", "repo": "web", "managed": false, "path": s.tree("1001", "web")}
	s.fail("lead", "task attached", attach)
	s.ok("dev-1001", "task attached", attach)
	s.bind("replacement", "1001")
	h := Object{"id": "1001", "revision": 3, "owners": Object{"web": "replacement"}, "confirm": true}
	s.ok("lead", "task handoff", h)
	s.fail("lead", "task handoff", h)
	s.fail("dev-1001", "task attached", attach)
	s.ok("replacement", "task attached", attach)
	attach["repo"] = "api"
	s.fail("replacement", "task attached", attach)
}
func TestAdoptPartial(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "main")
	gitTest(t, p, "switch", "-c", "work/in-progress")
	write(t, filepath.Join(p, "main.txt"), "staged\n")
	gitTest(t, p, "add", "main.txt")
	write(t, filepath.Join(p, "main.txt"), "user edit\n")
	write(t, filepath.Join(p, "new file.txt"), "new")
	write(t, filepath.Join(p, "local.ignored"), "local-only")
	j := s.setup(Object{"web": Object{"path": "repos/web"}})
	if j["state"] != "pending_takeover" {
		t.Fatal(j)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(gitTest(t, p, "status", "--porcelain"), gitTest(t, p, "stash", "list"), gitTest(t, p, "diff"))
		}
	})
	result := s.ok("lead", "task adopt", Object{"id": "42", "title": "恢复", "repositories": Object{"web": Object{"branch": "work/in-progress"}}, "confirm": true})
	if result["state"] != "pending" {
		t.Fatal(result)
	}
	q := s.tree("42", "web")
	if gitTest(t, q, "show", ":main.txt") != "staged" || content(t, filepath.Join(q, "main.txt")) != "user edit\n" ||
		content(t, filepath.Join(q, "new file.txt")) != "new" || content(t, filepath.Join(p, "local.ignored")) != "local-only" {
		t.Fatal("edits lost")
	}
	if gitTest(t, p, "branch", "--show-current") != "main" || gitTest(t, p, "status", "--porcelain") != "" || gitTest(t, p, "stash", "list") != "" {
		t.Fatal("original changed")
	}
	s.bind("worker", "42")
	s.ok("lead", "task handoff", Object{"id": "42", "revision": 2, "owners": Object{"web": "worker"}, "confirm": true})
}
func TestUnbornRepo(t *testing.T) {
	s := lab(t)
	p := s.file("repos/new")
	must(t, os.MkdirAll(p, 0700))
	gitTest(t, p, "init", "-q", "-b", "main")
	s.setup(Object{"new": Object{"path": "repos/new"}})
	s.create("first", "new")
	s.refused("lead", "task plan", Object{"title": "同名任务", "repositories": Object{"new": Object{"branch": "feat/first"}}}, "已登记")
	if gitTest(t, s.tree("first", "new"), "branch", "--show-current") != "feat/first" || gitTest(t, p, "for-each-ref", "refs/heads") != "" {
		t.Fatal("unexpected branch")
	}
}
