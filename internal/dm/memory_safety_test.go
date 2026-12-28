package dm

import (
	"os"
	"testing"
)

func technical(id string) fact {
	return fact{ID: id, Kind: "technical", Scope: "project", Topic: "runtime " + id, Source: "fixture", Evidence: "checked", Text: "first"}
}
func TestMemoryProcessExit(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("ops")
	f := technical("build")
	f.Files = []string{"readme.txt"}
	write(t, s.file("readme.txt"), "build 1")
	input := Object{"fact": f, "state": "active"}
	active := s.file(meta + "/memory/current/build.yaml")
	journal := s.file(meta + "/" + memoryWriteFile)
	history := "memory/history/build/000001.yaml"
	// New record before commit. No other session may see it after recovery.
	s.interrupt("ops", "memory put", input, memoryFile, 1)
	if !exists(active) || !exists(journal) {
		t.Fatal("checkpoint not exercised")
	}
	if len(s.ok("lead", "memory read", nil)["items"].([]any)) != 0 || exists(active) || exists(journal) {
		t.Fatal("uncommitted memory leaked")
	}
	s.ok("ops", "memory put", input)
	old := content(t, active)
	f.Text = "revised"
	input["revision"] = 1
	input["reason"] = "better evidence"
	input["fact"] = f
	s.interrupt("ops", "memory put", input, memoryFile, 1)
	// A manual edit between exit and restart must stop automatic rollback.
	staged := content(t, active)
	if old == staged {
		t.Fatal("did not stage revision")
	}
	edited := staged + "# manual annotation\n"
	write(t, active, edited)
	s.refused("lead", "memory read", nil, "尚未登记")
	if content(t, active) != edited || !exists(journal) {
		t.Fatal("lost concurrent manual change")
	}
	write(t, active, staged)
	idx, e := w.memoryIndex()
	must(t, e)
	if idx.Version != 1 || content(t, active) != old || exists(journal) {
		t.Fatal("rollback did not restore original record")
	}
	// Index committed, process stopped before archiving the superseded record.
	s.interrupt("ops", "memory put", input, history, 1)
	if !exists(journal) || exists(s.file(meta+"/"+history)) {
		t.Fatal("archive checkpoint not reached")
	}
	for range 2 {
		idx, e = w.memoryIndex()
		must(t, e)
		if idx.Version != 2 || idx.Records[f.ID].Fact.Text != f.Text || len(idx.Changes) != 2 || exists(journal) {
			t.Fatal("committed revision lost or duplicated")
		}
	}
	var archived memory
	must(t, w.read(history, &archived))
	if archived.State != "superseded" || archived.Fact.Text != "first" || archived.Revision != 1 {
		t.Fatal("wrong historical revision")
	}
	// A cross-folder move interrupted after committing must remove only the
	// previous generated view and retain the new revision in its destination.
	input = Object{"fact": Object{"id": f.ID}, "state": "archived", "revision": 2, "reason": "retired"}
	s.interrupt("lead", "memory put", input, "memory/history/build/000002.yaml", 1)
	idx, e = w.memoryIndex()
	must(t, e)
	if exists(active) || idx.Version != 3 || !exists(s.file(meta+"/memory/history/build/000003.yaml")) {
		t.Fatal("retirement did not converge")
	}
}

func TestMemoryWriteProtection(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	r := rememberArgs{Fact: technical("guide"), State: "active"}
	current := "memory/current/guide.yaml"
	pending := "memory/pending/guide.yaml"
	p := s.file(meta + "/" + current)
	write(t, p, "manual")
	_, e := remember(w, r)
	wantError(t, e, "尚未登记")
	if content(t, p) != "manual" {
		t.Fatal("adopted unregistered file")
	}
	must(t, os.Remove(p))
	_, e = remember(w, r)
	must(t, e)
	before := content(t, p)
	r.Fact.Text = "changed"
	r.Revision = 1
	r.Reason = "new evidence"
	write(t, p, before+"# external edit\n")
	_, e = remember(w, r)
	wantError(t, e, "尚未登记")
	if content(t, p) != before+"# external edit\n" {
		t.Fatal("overwrote edited memory")
	}
	write(t, p, before)
	for _, file := range []string{memoryWriteFile, current, memoryFile} {
		_, e = remember(rejectRecord(t, w, file, 1), r)
		wantError(t, e, errInterrupted.Error())
		idx, e := w.memoryIndex()
		must(t, e)
		if idx.Version != 1 || content(t, p) != before || exists(s.file(meta+"/"+memoryWriteFile)) {
			t.Fatal("inconsistent memory after failure", file)
		}
	}
	r.State = "pending"
	_, e = remember(rejectRecord(t, w, memoryFile, 1), r)
	wantError(t, e, errInterrupted.Error())
	if exists(s.file(meta+"/"+pending)) || content(t, p) != before {
		t.Fatal("partly moved record")
	}
	write(t, s.file(meta+"/"+pending), "unregistered text")
	_, e = remember(w, r)
	wantError(t, e, "尚未登记")
	if content(t, s.file(meta+"/"+pending)) != "unregistered text" {
		t.Fatal("overwrote pending document")
	}
}

func TestMemoryRecoveryValidation(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	first := memory{Fact: technical("a"), Revision: 1, Version: 1, State: "active"}
	next := first
	next.Revision = 2
	next.Version = 2
	brokenRecord(t, w, memoryWriteFile, func() error { _, e := w.memoryIndex(); return e })
	brokenRecord(t, w, memoryFile, func() error { _, e := w.memoryIndex(); return e })
	for _, bad := range []memoryWrite{{}, {Before: &first, After: first}, {Before: &first, After: next}} {
		must(t, w.save(memoryWriteFile, bad))
		_, e := w.memoryIndex()
		wantError(t, e, "记忆")
	}
	must(t, os.Remove(s.file(meta+"/"+memoryWriteFile)))
	must(t, w.save(memoryFile, memoryIndex{Records: map[string]memory{"mismatch": first}}))
	_, e := w.memoryIndex()
	wantError(t, e, "记忆索引异常")
	must(t, w.save(memoryFile, Object{"records": nil}))
	if idx, e := w.memoryIndex(); e != nil || idx.Records == nil {
		t.Fatal("empty index invalid", e)
	}
	// A third party may have occupied a history path after we committed.
	idx := memoryIndex{Records: map[string]memory{"a": next}, Version: 2}
	must(t, w.save(memoryFile, idx))
	must(t, w.save(memoryWriteFile, memoryWrite{Before: &first, After: next}))
	_, e = w.memoryIndex()
	wantError(t, e, "缺失")
	must(t, w.save(next.path(), next))
	path := s.file(meta + "/memory/history/a/000001.yaml")
	write(t, path, "manual history")
	_, e = w.memoryIndex()
	wantError(t, e, "尚未登记")
	if content(t, path) != "manual history" {
		t.Fatal("history clobbered")
	}
}

func TestMemoryInputBoundaries(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	viewer := s.workspace("unknown")
	f := technical("build")
	r := rememberArgs{Fact: f, State: "active"}
	for _, scope := range []string{"module/title", "repo/web", "task/1"} {
		must(t, w.memoryScope(scope))
	}
	for _, scope := range []string{"unknown/x", "task", "task/missing", "repo/unknown"} {
		wantError(t, w.memoryScope(scope), "")
	}
	_, e := remember(viewer, r)
	wantError(t, e, "")
	_, e = recall(viewer, readMemoryArgs{})
	wantError(t, e, "")
	_, e = ackMemory(viewer, cursor{})
	wantError(t, e, "")
	for _, edit := range []func(*rememberArgs){
		func(v *rememberArgs) { v.Fact.ID = "../x" },
		func(v *rememberArgs) { v.State = "unknown" },
		func(v *rememberArgs) { v.Fact.Text = "" },
		func(v *rememberArgs) { v.Fact.Scope = "unknown" },
		func(v *rememberArgs) { v.Fact.Evidence = "" },
		func(v *rememberArgs) { v.Fact.Files = []string{"../outside"} },
		func(v *rememberArgs) { v.Fact.Files = []string{".env"} },
		func(v *rememberArgs) { v.Fact.Files = []string{"absent.txt"} },
		func(v *rememberArgs) { v.Fact.References = []string{v.Fact.ID} },
	} {
		v := r
		edit(&v)
		_, e = remember(w, v)
		wantError(t, e, "")
	}
	brokenRecord(t, w, memoryFile, func() error { _, e := remember(w, r); return e })
	brokenRecord(t, w, memoryFile, func() error { _, e := recall(w, readMemoryArgs{}); return e })
	brokenRecord(t, w, memoryFile, func() error { _, e := ackMemory(w, cursor{}); return e })
	brokenRecord(t, w, "local/cursors/lead.yaml", func() error { _, e := recall(w, readMemoryArgs{}); return e })
	mustAck := cursor{Scopes: []string{"project"}}
	brokenRecord(t, w, "local/cursors/lead.yaml", func() error { _, e := ackMemory(w, mustAck); return e })
	_, e = remember(w, r)
	must(t, e)
	duplicate := r
	duplicate.Fact.ID = "another"
	_, e = remember(w, duplicate)
	wantError(t, e, "有效记录")
	r.Revision = 1
	unchanged, e := remember(w, r)
	must(t, e)
	if unchanged.(memory).Revision != 1 {
		t.Fatal("duplicated fact")
	}
	r.Fact.Text += " new information"
	_, e = remember(w, r)
	wantError(t, e, "修订原因")
	r.Fact.Topic = "other"
	r.Reason = "change"
	_, e = remember(w, r)
	wantError(t, e, "另建记录")
	saved, e := remember(w, rememberArgs{Fact: technical("future")})
	must(t, e)
	if saved.(memory).State != "pending" {
		t.Fatal("unverified record activated")
	}
	for _, c := range []cursor{{}, {Version: 5, Scopes: []string{"project"}}, {Version: -1, Scopes: []string{"project"}}} {
		_, e = ackMemory(w, c)
		wantError(t, e, "同步位置")
	}
	_, e = ackMemory(w, cursor{Version: 2, Scopes: []string{"project"}})
	must(t, e)
	_, e = ackMemory(w, mustAck)
	wantError(t, e, "已处理")
	wantError(t, w.memoryView("../invalid", nil, nil), "路径")
	wantError(t, w.memoryView("memory/current", nil, nil), "")
}
func TestMemoryStalePropagationFailure(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	f := technical("sdk")
	f.Files = []string{"sdk.txt"}
	write(t, s.file("sdk.txt"), "v1")
	_, e := remember(w, rememberArgs{Fact: f, State: "active"})
	must(t, e)
	dependent := technical("plan")
	dependent.References = []string{"sdk"}
	_, e = remember(w, rememberArgs{Fact: dependent, State: "active"})
	must(t, e)
	f.Text = "v2"
	_, e = remember(rejectRecord(t, w, "memory/pending/plan.yaml", 1), rememberArgs{Fact: f, State: "active", Revision: 1, Reason: "updated"})
	wantError(t, e, errInterrupted.Error())
	read, e := recall(w, readMemoryArgs{Full: true})
	must(t, e)
	items := read.(Object)["items"].([]memory)
	if len(items) != 1 || items[0].Fact.Text != "v2" {
		t.Fatal("stale dependent exposed")
	}
	write(t, s.file("sdk.txt"), "v3")
	_, e = recall(rejectRecord(t, w, memoryFile, 1), readMemoryArgs{})
	wantError(t, e, errInterrupted.Error())
	_, e = remember(rejectRecord(t, w, memoryFile, 1), rememberArgs{Fact: technical("other")})
	wantError(t, e, errInterrupted.Error())
	read, e = recall(w, readMemoryArgs{Full: true})
	must(t, e)
	if len(read.(Object)["items"].([]memory)) != 0 {
		t.Fatal("stale evidence survived")
	}
}
