package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func deriveInput(from, id, version string, files ...string) Object {
	return Object{"from_task": from, "title": "选型提速 " + id, "repositories": Object{"web": Object{"branch": "perf/" + id, "from_version": version, "carry_files": files}}}
}
func (s sandbox) derive(from, id, version string, files ...string) task {
	s.t.Helper()
	req := s.confirmTask(deriveInput(from, id, version, files...), id, "dev-"+id)
	s.bind("dev-"+id, id)
	s.ok("lead", "task create", req)
	return s.task(id)
}

func (s sandbox) publish(id string) string {
	s.t.Helper()
	req := Object{"id": id, "repo": "web", "account": "mock"}
	actor := "dev-" + id
	req["plan"] = s.ok(actor, "git push", req)["plan"]
	req["confirm"] = true
	return s.ok(actor, "git push", req)["verified"].(string)
}

func TestDeriveTaskVersions(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	a := s.tree("1", "web")
	first := changeCommit(t, a, "a", "sent")
	if s.publish("1") != first {
		t.Fatal("parent push")
	}
	last := changeCommit(t, a, "a", "local")
	s.ok("lead", "issue put", Object{"id": "slow", "title": "选型速度慢", "actual": "每次选型等待很久"})
	s.bind("dev-2", "2")
	proposal := deriveInput("1", "2", "")
	proposal["issues"] = []string{"slow"}
	s.ok("lead", "task create", s.confirmTask(proposal, "2", "dev-2"))
	t2 := s.task("2")
	b := t2.Repos["web"]
	if b.Start != first || b.Base != "main" || b.Origin.Tip != first || b.Origin.Version != "pushed" || t2.Parent != "1" || b.Delivery.Target != "main" || content(t, filepath.Join(s.tree("2", "web"), "a")) != "sent" {
		t.Fatalf("wrong origin: %+v", b)
	}
	for _, q := range []string{"选型", "2", "slow", "perf/2"} {
		if len(s.ok("lead", "task sources", Object{"query": q})["candidates"].([]any)) != 1 {
			t.Fatal(q)
		}
	}
	if len(s.ok("lead", "task sources", Object{"query": "no-match"})["candidates"].([]any)) != 0 {
		t.Fatal("unexpected candidate")
	}
	x := s.ok("lead", "task sources", Object{"id": "1"})["candidates"].([]any)[0].(Object)["repositories"].(Object)["web"].(Object)
	if x["local"] != last || x["pushed"] != first || x["dirty"] != false || x["recommended"] != "pushed" {
		t.Fatal(x)
	}
	if got := s.derive("1", "3", "local").Repos["web"].Start; got != last {
		t.Fatal(got)
	}
	s.refused("lead", "task plan", deriveInput("1", "4", "remote"), "获取")
	s.ok("lead", "git fetch", Object{"repo": "web", "base": "origin/feat/1", "confirm": true})
	if got := s.derive("1", "4", "remote").Repos["web"].Start; got != first {
		t.Fatal(got)
	}
	gitTest(t, repo, "update-ref", "refs/remotes/origin/feat/1", last)
	s.refused("lead", "task plan", deriveInput("1", "5", "remote"), "变化")
	if got := s.derive("1", "5", "baseline").Repos["web"]; got.Origin != nil || got.Start != gitTest(t, repo, "rev-parse", "main") {
		t.Fatal(got)
	}
}

func TestDeriveSelectedWorkAndRepair(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	a := s.tree("1", "web")
	head := changeCommit(t, a, "a.txt", "original")
	write(t, filepath.Join(a, "a.txt"), "staged")
	gitTest(t, a, "add", "a.txt")
	write(t, filepath.Join(a, "a.txt"), "working")
	write(t, filepath.Join(a, "new file.txt"), "new")
	write(t, filepath.Join(a, "unrelated.txt"), "excluded")
	write(t, filepath.Join(a, ".env"), "hidden")
	stage := gitTest(t, a, "write-tree")
	for _, bad := range []Object{deriveInput("missing", "2", "local"), deriveInput("1", "2", "bad"), deriveInput("1", "2", "pushed"), deriveInput("1", "2", "working"), deriveInput("1", "2", "working", ".env"), deriveInput("1", "2", "baseline", "a.txt"), deriveInput("1", "2", "local", "a.txt")} {
		s.fail("lead", "task plan", bad)
	}
	wrong := deriveInput("1", "2", "local")
	wrong["depends_on"] = []string{"1"}
	s.refused("lead", "task plan", wrong, "重复")
	req := s.confirmTask(deriveInput("1", "2", "working", "a.txt", "new file.txt"), "2", "dev-2")
	s.bind("dev-2", "2")
	write(t, filepath.Join(a, "a.txt"), "later")
	s.refused("lead", "task create", req, "PLAN_CHANGED")
	write(t, filepath.Join(a, "a.txt"), "working")
	s.interrupt("lead", "task create", req, "tasks/2/task.yaml", 2)
	b := s.tree("2", "web")
	s.ok("lead", "task repair", Object{"id": "2", "confirm": true})
	if content(t, filepath.Join(b, "a.txt")) != "working" || content(t, filepath.Join(b, "new file.txt")) != "new" || exists(filepath.Join(b, "unrelated.txt")) || exists(filepath.Join(b, ".env")) || gitTest(t, b, "rev-parse", "HEAD") != head || gitTest(t, b, "diff", "--cached") != "" || gitTest(t, a, "write-tree") != stage || gitTest(t, a, "show", ":a.txt") != "staged" {
		t.Fatal("copy or index isolation failed")
	}
	w := s.workspace("lead")
	must(t, os.WriteFile(filepath.Join(b, "a.txt"), []byte("different"), 0600))
	wantError(t, w.applyCarry(s.task("2"), "web", at(b)), "已有其他")
	write(t, filepath.Join(a, "a.txt"), "newer")
	wantError(t, w.applyCarry(s.task("2"), "web", at(b)), "SNAPSHOT_CHANGED")
	if content(t, filepath.Join(b, "a.txt")) != "different" {
		t.Fatal("repair overwrote user edit")
	}
}
