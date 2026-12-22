package dm

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func finishArgsFor[T any](t *testing.T, in Object) T {
	t.Helper()
	raw, e := json.Marshal(in)
	must(t, e)
	var v T
	must(t, json.Unmarshal(raw, &v))
	return v
}

func TestFinishMemoryOutlivesParent(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.derive("1", "2", "local")
	w := s.workspace("lead")
	f := technical("constraints")
	f.Scope = "task/1"
	f.Text = "version one"
	item := Object{"state": "active", "fact": f}
	s.ok("lead", "memory put", item)
	s.ok("dev-1", "task attached", Object{"id": "1", "repo": "web", "managed": false, "path": s.tree("1", "web")})
	input := s.finishInput("1", "single", false)
	brokenRecord(t, w, memoryFile, func() error { _, e := finishTask(w, finishArgsFor[finishTaskArgs](t, input)); return e })
	ar := s.archiveInput(input)
	s.refused("lead", "task archived", ar, "解除")
	ar["detached"] = Object{"1": []string{"web"}}
	f.Text = "version two"
	item["fact"], item["revision"], item["reason"] = f, 1, "changed interface"
	s.ok("lead", "memory put", item)
	s.refused("lead", "task archived", ar, "交接记忆")
	p := s.file(meta + "/memory/current/constraints.yaml")
	original, e := os.ReadFile(p)
	must(t, e)
	write(t, p, "user edit")
	s.refused("lead", "task close", input, "记忆文件")
	if !exists(s.tree("1", "web")) {
		t.Fatal("lost tree during failed extraction")
	}
	must(t, atomic(p, original))
	ar = s.archiveInput(input)
	ar["detached"] = Object{"1": []string{"web"}}
	s.ok("lead", "task archived", ar)
	if exists(p) {
		t.Fatal("active parent memory left")
	}
	history := "memory/history/constraints/000002.yaml"
	if !strings.Contains(content(t, s.file(meta+"/"+history)), "version two") {
		t.Fatal("history revision missing")
	}
	doc := s.ok("dev-2", "task context", Object{"id": "2"})["handovers"].(Object)["1"].(Object)
	path := s.file(meta + "/" + doc["path"].(string))
	if !strings.Contains(content(t, path), history) {
		t.Fatal("no durable memory link")
	}
	s.fail("dev-1", "task context", Object{"id": "2"})
	s.fail("lead", "task context", Object{"id": "missing"})
	brokenRecord(t, w, finishNote("1"), func() error { _, e := taskContext(w, byID{ID: "2"}); return e })
	write(t, path, "changed after archival")
	s.refused("dev-2", "task context", Object{"id": "2"}, "记忆")
	s.fail("lead", "task close", Object{"id": "1", "mode": "single"})
	tree := s.ok("lead", "task close", Object{"id": "1", "mode": "tree"})
	if len(tree["members"].([]any)) != 1 {
		t.Fatal(tree)
	}
}

func TestFinishRecoveryBoundaries(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	w := s.workspace("lead")
	s.fail("lead", "task close", Object{"id": "missing"})
	s.fail("lead", "task close", Object{"id": "missing", "mode": "single"})
	s.fail("lead", "task archived", Object{"id": "1", "ticket": "missing", "confirm": true})
	s.fail("dev-1", "task archived", Object{"id": "1"})
	brokenRecord(t, w, finishFile("1"), func() error { _, e := finishTask(w, finishTaskArgs{ID: "1"}); return e })
	brokenRecord(t, w, sessionsFile, func() error { _, e := w.planFinish(finishTaskArgs{ID: "1", Mode: "single"}); return e })
	head := changeCommit(t, s.tree("1", "web"), "local", "not delivered")
	a := s.finishInput("1", "single", true)
	turns := a["turns"].(Object)
	turns["lead"] = "unexpected"
	s.refused("lead", "task close", a, "会话范围")
	delete(turns, "lead")
	if _, e := finishTask(rejectRecord(t, w, finishFile("1"), 1), finishArgsFor[finishTaskArgs](t, a)); !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	in := finishArgsFor[finishReceipt](t, s.archiveInput(a))
	var original finishRecord
	must(t, w.read(finishFile("1"), &original))
	forged := original
	forged.Scope.Mode = "tree"
	must(t, w.save(finishFile("1"), forged))
	_, e := archiveFinish(w, in)
	wantError(t, e, "不匹配")
	must(t, w.save(finishFile("1"), original))
	for _, fail := range []struct {
		file string
		n    int
	}{{"local/task-finish/", 1}, {finishFile("1"), 1}, {finishFile("1"), 2}, {finishNote("1"), 1}} {
		if _, e := archiveFinish(rejectRecord(t, w, fail.file, fail.n), in); !errors.Is(e, errInterrupted) {
			t.Fatal(fail, e)
		}
		if !exists(s.tree("1", "web")) {
			t.Fatal(fail)
		}
	}
	menu := s.ok("lead", "task close", Object{"id": "1"})
	if menu["pending"].(Object)["started"] != true {
		t.Fatal(menu)
	}
	plan := s.ok("lead", "task close", Object{"id": "1", "mode": "single", "preserve_unmerged": true, "replace_ticket": in.Ticket})
	if len(plan["members"].([]any)) != 1 {
		t.Fatal(plan)
	}
	wrong := in
	wrong.Receipts = map[string]string{"dev-1": "unverified"}
	_, e = archiveFinish(w, wrong)
	wantError(t, e, "中断前")
	extra := filepath.Join(s.tree("1", "web"), "user edit")
	write(t, extra, "keep")
	_, e = archiveFinish(w, in)
	wantError(t, e, "条件已变")
	must(t, os.Remove(extra))
	backup := "refs/dev-mgmt/finished/1/" + head
	gitTest(t, repo, "update-ref", backup, "main")
	_, e = archiveFinish(w, in)
	wantError(t, e, "引用异常")
	gitTest(t, repo, "update-ref", "-d", backup)
	if _, e := archiveFinish(rejectGit(t, w, 1, "update-ref", backup), in); e == nil {
		t.Fatal("failed backup ignored")
	}
	if _, e := archiveFinish(rejectRecord(t, w, finishFile("1"), 1), in); !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	if s.task("1").State != "closed" || gitTest(t, repo, "rev-parse", backup) != head {
		t.Fatal("no surviving branch")
	}
	_, e = archiveFinish(w, in)
	must(t, e)
	s.fail("lead", "task close", Object{"id": "1", "mode": "tree"})
}

func TestFinishExperimentAndCycles(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.derive("1", "2", "local")
	w := s.workspace("lead")
	a := s.task("1")
	a.Parent = "2"
	must(t, a.save(w))
	s.refused("lead", "task close", Object{"id": "1"}, "环")
	s.refused("lead", "task close", Object{"id": "1", "mode": "tree"}, "环")
	a.Parent = ""
	must(t, a.save(w))
	x := experiment{ID: "check", Repo: "web", Owner: "dev-1", Worktree: "worktrees/experiments/check/web", State: "creating"}
	file := "local/experiments/check/web.yaml"
	must(t, w.save(file, x))
	req := Object{"id": "1", "mode": "tree"}
	s.refused("lead", "task close", req, "实验")
	x.State = "active"
	must(t, w.save(file, x))
	if len(s.ok("lead", "task close", req)["blocked"].([]any)) == 0 {
		t.Fatal("lost experiment")
	}
	x.State = "closed"
	must(t, w.save(file, x))
	ar := s.archiveInput(s.finishInput("1", "tree", false))
	s.interrupt("lead", "task archived", ar, finishFile("1"), 2)
	s.derive("1", "3", "local")
	s.refused("lead", "task archived", ar, "派生范围变化")
	if !exists(s.tree("2", "web")) || !exists(s.tree("3", "web")) {
		t.Fatal("new descendants removed")
	}
	if ids, e := w.descendants("1"); e != nil || !slices.Equal(ids, []string{"2", "3"}) {
		t.Fatal(ids, e)
	}
	req["replace_ticket"] = "unexpected"
	s.refused("lead", "task close", req, "原票据")
	req["replace_ticket"] = ar["ticket"]
	p := s.ok("lead", "task close", req)
	if len(p["members"].([]any)) != 3 {
		t.Fatal(p)
	}
	req["plan"], req["confirm"], req["idle"] = p["plan"], true, true
	req["turns"] = Object{"dev-1": "end", "dev-2": "end", "dev-3": "end"}
	notes := Object{}
	for _, id := range []string{"1", "2", "3"} {
		notes[id] = handoverNote{Progress: "rechecked", Review: "stable", Next: "none", Decisions: "keep", Open: "none"}
	}
	req["notes"] = notes
	if _, err := finishTask(rejectRecord(t, w, "state/task-finish/history/", 1), finishArgsFor[finishTaskArgs](t, req)); !errors.Is(err, errInterrupted) {
		t.Fatal(err)
	}
	replacement := s.archiveInput(req)
	s.fail("lead", "task archived", ar)
	s.ok("lead", "task archived", replacement)
	if s.task("3").State != "closed" {
		t.Fatal("replacement did not finish")
	}
	s.fail("lead", "task close", req)
}

func TestFinishParkInterrupted(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	w := s.workspace("lead")
	head := changeCommit(t, s.tree("1", "web"), "local", "unpublished")
	req := finishArgsFor[finishReceipt](t, s.archiveInput(s.finishInput("1", "park", false)))
	for _, fail := range []string{"tasks/1/task.yaml", "tasks/1/parking/web.yaml", sessionsFile} {
		if _, e := archiveFinish(rejectRecord(t, w, fail, 1), req); !errors.Is(e, errInterrupted) {
			t.Fatal(fail, e)
		}
		if fail == sessionsFile {
			s.refused("lead", "task close", Object{"id": "1", "mode": "park", "replace_ticket": req.Ticket}, "正在回收")
		}
		if gitTest(t, repo, "rev-parse", "feat/1") != head {
			t.Fatal("park lost branch")
		}
	}
	_, e := archiveFinish(w, req)
	must(t, e)
	if exists(s.tree("1", "web")) || s.task("1").State != "paused" {
		t.Fatal("park")
	}
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("1", "single", true)))
	if gitTest(t, repo, "rev-parse", "refs/dev-mgmt/finished/1/"+head) != head || s.task("1").State != "closed" {
		t.Fatal("lost parked tip")
	}
	var r retire
	must(t, w.read("tasks/1/retire/web.yaml", &r))
	if r.Head != head {
		t.Fatal(r)
	}
}
