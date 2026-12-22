package dm

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (s sandbox) finishInput(id, mode string, preserve bool) Object {
	s.t.Helper()
	input := Object{"id": id, "mode": mode, "preserve_unmerged": preserve}
	plan := s.ok("lead", "task close", input)
	if len(plan["blocked"].([]any)) != 0 {
		s.t.Fatal("unexpected blockers", plan)
	}
	notes, turns := Object{}, Object{}
	for _, item := range plan["members"].([]any) {
		m := item.(Object)
		notes[m["id"].(string)] = Object{"progress": "完成选型验证", "decisions": "保留排序约定", "open": "需复验缓存", "next": "核实耗时", "memory_review": "已核实接口、基准和本次任务决策", "references": []string{"docs/research/选型/调研.md"}}
		for _, sid := range m["sessions"].([]any) {
			turns[sid.(string)] = "last-" + sid.(string)
		}
	}
	input["notes"], input["turns"], input["idle"], input["plan"], input["confirm"] = notes, turns, true, plan["plan"], true
	return input
}
func (s sandbox) archiveInput(input Object) Object {
	s.t.Helper()
	rec := s.ok("lead", "task close", input)
	receipts := Object{}
	for sid := range input["turns"].(Object) {
		receipts[sid] = "mock-desktop-" + sid
	}
	return Object{"id": input["id"], "ticket": rec["ticket"], "turns": input["turns"], "receipts": receipts, "confirm": true}
}

func TestFinishSingleWhileChildIsDirty(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a, b := s.tree("1", "web"), s.tree("2", "web")
	head := changeCommit(t, a, "selection", "v1")
	s.publish("1")
	s.receiptFor("1", head, "main", "open", "")
	s.derive("1", "2", "")
	write(t, filepath.Join(b, "selection"), "stage")
	gitTest(t, b, "add", "selection")
	write(t, filepath.Join(b, "selection"), "work")
	write(t, filepath.Join(b, "new"), "manual")
	idx := gitTest(t, b, "write-tree")
	before := fingerprint(s.task("2"))
	menu := s.ok("lead", "task close", Object{"id": "1"})
	if len(menu["choices"].([]any)) != 3 || menu["descendants"].([]any)[0] != "2" {
		t.Fatal(menu)
	}
	normal := s.ok("lead", "task close", Object{"id": "1", "mode": "single"})
	if len(normal["blocked"].([]any)) == 0 {
		t.Fatal("unmerged branch lost protection")
	}
	ar := s.archiveInput(s.finishInput("1", "single", true))
	if !exists(a) {
		t.Fatal("removed before archive")
	}
	done := s.ok("lead", "task archived", ar)
	if done["stage"] != "done" || s.task("1").State != "closed" || exists(a) || gitTest(t, repo, "for-each-ref", "refs/heads/feat/1") != "" || gitTest(t, repo, "rev-parse", "refs/dev-mgmt/finished/1/"+head) != head || gitTest(t, remote, "rev-parse", "feat/1") != head {
		t.Fatal(done)
	}
	if fingerprint(s.task("2")) != before || gitTest(t, b, "rev-parse", "HEAD") != head || gitTest(t, b, "write-tree") != idx || content(t, filepath.Join(b, "selection")) != "work" || content(t, filepath.Join(b, "new")) != "manual" {
		t.Fatal("child changed")
	}
	ctx := s.ok("dev-2", "task context", Object{"id": "2"})
	path := ctx["handovers"].(Object)["1"].(Object)["path"].(string)
	if !strings.Contains(content(t, s.file(meta+"/"+path)), "保留排序约定") {
		t.Fatal(ctx)
	}
	gitTest(t, b, "restore", "--staged", "selection")
	s.commit("2", "web", "selection")
	s.commit("2", "web", "new")
	child := s.publish("2")
	if gitTest(t, remote, "rev-parse", "perf/2") != child {
		t.Fatal("child cannot push")
	}
	s.receiptFor("2", child, "feat/1", "draft", "")
	s.receiptFor("1", head, "main", "merged", head)
	w := s.workspace("lead")
	wantError(t, w.checkDelivery(s.task("2"), "web", at(b)), "尚未核实合入")
	gitTest(t, repo, "push", "origin", head+":refs/heads/main")
	s.ok("lead", "git fetch", Object{"repo": "web", "base": "main", "confirm": true})
	must(t, w.checkDelivery(s.task("2"), "web", at(b)))
	s.receiptFor("2", child, "main", "merged", child)
	gitTest(t, repo, "push", "origin", child+":refs/heads/main")
	s.ok("lead", "git fetch", Object{"repo": "web", "base": "main", "confirm": true})
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("2", "single", false)))
	if s.task("2").State != "closed" {
		t.Fatal("child deadlocked")
	}
}

func TestFinishTreeOrderingAndRecovery(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.derive("1", "2", "local")
	s.derive("1", "3", "local")
	s.derive("2", "4", "local")
	s.create("5", "web")
	input := s.finishInput("1", "tree", false)
	ar := s.archiveInput(input)
	write(t, filepath.Join(s.tree("3", "web"), "late"), "new content")
	s.refused("lead", "task archived", ar, "PLAN_CHANGED")
	if !exists(s.tree("4", "web")) {
		t.Fatal("partial deletion before full validation")
	}
	must(t, os.Remove(filepath.Join(s.tree("3", "web"), "late")))
	s.interrupt("lead", "task archived", ar, "state/task-finish/1.yaml", 3)
	if s.task("4").State != "closed" || s.task("2").State == "closed" {
		t.Fatal("expected leaf first")
	}
	broken := maps.Clone(ar)
	broken["receipts"] = Object{}
	s.fail("lead", "task archived", broken)
	s.fail("lead", "task close", Object{"id": "1", "mode": "tree"})
	s.ok("lead", "task archived", ar)
	s.ok("lead", "task archived", ar)
	for _, id := range []string{"1", "2", "3", "4"} {
		if exists(s.tree(id, "web")) || s.task(id).State != "closed" {
			t.Fatal(id)
		}
	}
	if !exists(s.tree("5", "web")) || s.task("5").State != "developing" {
		t.Fatal("removed unrelated task")
	}
}

func TestFinishParkRestore(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	a := s.tree("1", "web")
	head := changeCommit(t, a, "a", "ready")
	s.publish("1")
	s.derive("1", "2", "")
	ar := s.archiveInput(s.finishInput("1", "park", false))
	s.ok("lead", "task archived", ar)
	p := s.task("1")
	if exists(a) || p.State != "paused" || p.Repos["web"].Parked != head || gitTest(t, repo, "rev-parse", "feat/1") != head || gitTest(t, remote, "rev-parse", "feat/1") != head {
		t.Fatal("park lost branch")
	}
	s.fail("dev-1", "task context", Object{"id": "1"})
	s.bind("new-dev", "1")
	s.ok("lead", "task resume", Object{"id": "1", "repo": "web", "confirm": true, "revision": p.Rev})
	s.ok("lead", "task handoff", Object{"id": "1", "owners": Object{"web": "new-dev"}, "revision": s.task("1").Rev, "confirm": true})
	if content(t, filepath.Join(a, "a")) != "ready" || s.task("1").State != "developing" {
		t.Fatal("restore failed")
	}
	s.ok("new-dev", "task context", Object{"id": "1"})
}

func TestFinishMemoryAndReceiptGuard(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.fail("ops", "task close", Object{"id": "1"})
	s.fail("lead", "task close", Object{"id": "../bad"})
	s.fail("lead", "task close", Object{"id": "1", "confirm": true})
	s.fail("lead", "task close", Object{"id": "1", "mode": "bad"})
	in := s.finishInput("1", "single", false)
	for k, v := range (Object{"notes": Object{}, "turns": Object{}, "idle": false, "plan": "changed"}) {
		bad := maps.Clone(in)
		bad[k] = v
		s.fail("lead", "task close", bad)
	}
	notes := in["notes"].(Object)["1"].(Object)
	notes["memory_review"] = ""
	s.fail("lead", "task close", in)
	notes["memory_review"] = sampleAssignment + "placeholder"
	s.fail("lead", "task close", in)
	notes["memory_review"] = "已检查任务结论"
	ar := s.archiveInput(in)
	for k, v := range (Object{"ticket": "stale", "confirm": false, "receipts": Object{"dev-1": ""}, "turns": Object{"dev-1": "new"}}) {
		bad := maps.Clone(ar)
		bad[k] = v
		s.fail("lead", "task archived", bad)
	}
	var rec finishRecord
	must(t, s.workspace("lead").read(finishFile("1"), &rec))
	write(t, s.file(meta+"/"+rec.Documents["1"].Path), "unexpected edit")
	s.refused("lead", "task archived", ar, "记忆")
	if !exists(s.tree("1", "web")) {
		t.Fatal("missing handover not protected")
	}
	ar = s.archiveInput(in)
	s.derive("1", "2", "local")
	s.refused("lead", "task archived", ar, "PLAN_CHANGED")
	if !slices.Equal(keys(in["turns"].(Object)), []string{"dev-1"}) {
		t.Fatal("unexpected sessions")
	}
}
