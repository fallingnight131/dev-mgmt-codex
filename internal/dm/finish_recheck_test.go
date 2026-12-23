package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFinishGuardedHandover(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("lead")
	s.ok("lead", "task create", Object{"id": "notes", "title": "Research", "non_code": true, "confirm": true})
	in := s.finishInput("notes", "single", false)
	req := finishArgsFor[finishTaskArgs](t, in)
	req.Turns = nil
	raw, e := finishTask(w, req)
	must(t, e)
	ticket := raw.(finishRecord).Ticket
	s.ok("lead", "task archived", Object{"id": "notes", "ticket": ticket, "confirm": true})
	_, e = archivedTask(w, archivedArgs{ID: "notes"})
	must(t, e)
	if _, e = w.finishHandover(closePlan{ID: "missing"}, handoverNote{}, nil, "single"); e == nil {
		t.Fatal("missing task")
	}
	if e = w.verifyFinishNote(finishDocument{Path: "../escape"}); e == nil {
		t.Fatal("escaped handover")
	}
	if e = protectClosure(w, closePlan{Repos: []retire{{Repo: "unknown", BackupRef: "unverified"}}}); e == nil {
		t.Fatal("missing backup repository")
	}
	s.create("1", "web")
	in = s.finishInput("1", "single", false)
	before := s.task("1")
	_, e = closeTask(w, closeArgs{ID: "1", Confirm: true, Plan: "wrong"})
	if e == nil {
		t.Fatal("missing authorization")
	}
	req = finishArgsFor[finishTaskArgs](t, in)
	note := req.Notes["1"]
	note.Progress = strings.Repeat("p", 257<<10)
	req.Notes["1"] = note
	_, e = finishTask(w, req)
	wantError(t, e, "精简")
	f := technical("runtime")
	f.Scope = "task/1"
	f.Files = []string{"evidence"}
	write(t, s.file("evidence"), "v1")
	s.ok("lead", "memory put", Object{"state": "active", "fact": f})
	write(t, s.file("evidence"), "v2")
	if _, e := finishTask(rejectRecord(t, w, memoryWriteFile, 1), finishArgsFor[finishTaskArgs](t, in)); e == nil {
		t.Fatal("memory failed")
	}
	old := s.file(meta + "/memory/history/runtime/000002.yaml")
	write(t, old, "reserved by user")
	s.fail("lead", "task close", in)
	if content(t, old) != "reserved by user" {
		t.Fatal("overwritten memory")
	}
	must(t, os.Remove(old))
	brokenRecord(t, w, instancesFile, func() error { _, e := finishTask(w, finishTaskArgs{ID: "1"}); return e })
	ar := s.archiveInput(in)
	var rec finishRecord
	must(t, w.read(finishFile("1"), &rec))
	m := rec.Scope.Members[0]
	receipt := finishArgsFor[finishReceipt](t, ar)
	changed := before
	changed.Rev++
	wantError(t, w.finishMember(changed, m, rec, receipt), "中断")
	brokenRecord(t, w, instancesFile, func() error { return w.finishMember(before, m, rec, receipt) })
	wrong := m
	wrong.Repos = append([]retire(nil), m.Repos...)
	wrong.Repos[0].Branch = "unexpected"
	wantError(t, w.finishMember(before, wrong, rec, receipt), "分支")
	rec.Scope.Mode = "park"
	changed = before
	changed.State = "paused"
	wantError(t, w.finishMember(changed, wrong, rec, receipt), "归属")
	changed.State = "closing"
	must(t, changed.save(w))
	if p := s.ok("lead", "task close", Object{"id": "1", "mode": "single"}); len(p["blocked"].([]any)) == 0 {
		t.Fatal("not blocked")
	}
	if !exists(filepath.Join(s.tree("1", "web"), ".git")) {
		t.Fatal("precondition removed worktree")
	}
}

func TestFinishRecoveryPointerAndNewWork(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	ar := s.archiveInput(s.finishInput("1", "single", false))
	s.interrupt("lead", "task archived", ar, finishFile("1"), 2)
	file := filepath.Join(s.tree("1", "web"), "new")
	write(t, file, "preserve")
	s.refused("lead", "task archived", ar, "回收前发生变化")
	if content(t, file) != "preserve" {
		t.Fatal("lost edit")
	}
	w := s.workspace("lead")
	var rec finishRecord
	must(t, w.read(finishFile("1"), &rec))
	rec.Started = true
	rec.Next = 30
	must(t, w.save(finishFile("1"), rec))
	s.refused("lead", "task close", Object{"id": "1", "mode": "single", "replace_ticket": ar["ticket"]}, "进度异常")
	s.fail("lead", "task archived", ar)
}
