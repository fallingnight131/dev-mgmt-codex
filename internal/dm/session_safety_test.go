package dm

import "testing"

func TestSessionRolesAndReceipts(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	ops := s.workspace("ops")
	wantError(t, s.workspace("").require("primary"), "--session")
	brokenRecord(t, w, sessionsFile, func() error { return w.require("primary") })
	_, e := bindSession(ops, bindArgs{})
	wantError(t, e, "职责")
	for _, input := range []bindArgs{
		{Session: session{ID: "new", Role: "primary"}},
		{Session: session{ID: "../new", Role: "primary"}, Confirm: true},
		{Session: session{ID: "ops", Role: "primary"}, Confirm: true},
		{Session: session{ID: "next", Role: "operations"}, Confirm: true},
		{Session: session{ID: "next", Role: "development"}, Confirm: true},
		{Session: session{ID: "next", Role: "unsupported"}, Confirm: true},
	} {
		_, e := bindSession(w, input)
		wantError(t, e, "")
	}
	binding := bindArgs{Session: session{ID: "dev", Role: "development", Task: "1"}, Confirm: true}
	_, e = bindSession(w, binding)
	must(t, e)
	binding.Session.Title = "revised"
	out, e := bindSession(w, binding)
	must(t, e)
	if x := out.(sessions); len(x.Others) != 1 || x.find("dev").Title != "revised" {
		t.Fatal(x)
	}
	binding.Session.Task = "2"
	_, e = bindSession(w, binding)
	wantError(t, e, "其他职责")
	m := message{ID: "m", Target: "ops", Summary: "test summary", Status: "pending"}
	brokenRecord(t, w, sessionsFile, func() error { _, e := recordMessage(w, m); return e })
	brokenRecord(t, w, "local/messages/m.yaml", func() error { _, e := recordMessage(w, m); return e })
	for _, bad := range []message{
		{ID: "../m", Target: "ops"}, {ID: "m", Target: "ops", Summary: sampleAssignment + "sample-secret"},
		{ID: "m", Target: "missing"}, {ID: "m", Target: "ops", Status: "cancelled"},
	} {
		_, e := recordMessage(w, bad)
		wantError(t, e, "")
	}
	_, e = recordMessage(w, m)
	must(t, e)
	other := m
	other.Target = "dev"
	_, e = recordMessage(w, other)
	wantError(t, e, "已被使用")
	m.Status = "sent"
	_, e = recordMessage(w, m)
	wantError(t, e, "真实回执")
	m.Receipt = "fixture"
	_, e = recordMessage(w, m)
	must(t, e)
	m.Status = "started"
	_, e = recordMessage(ops, m)
	must(t, e)
	m.Status = "done"
	_, e = recordMessage(rejectRecord(t, ops, "local/messages/m.yaml", 1), m)
	wantError(t, e, errInterrupted.Error())
	var old recorded
	must(t, w.read("local/messages/m.yaml", &old))
	if old.Source != "lead" || old.Status != "started" {
		t.Fatal("lost source or acknowledged an unsaved message")
	}
	_, e = recordMessage(ops, m)
	must(t, e)
	m.Status = "pending"
	_, e = recordMessage(w, m)
	wantError(t, e, "倒退")
}

func TestSessionTransferProcessExit(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	lead := s.workspace("lead")
	next := s.workspace("next")
	a := transferArgs{Previous: "lead", Confirm: true, Evidence: "handover"}
	for _, bad := range []transferArgs{{}, {Previous: "lead", Confirm: true}, {Previous: "old", Evidence: "test", Confirm: true}} {
		_, e := transfer(next, bad)
		wantError(t, e, "")
	}
	_, e := transfer(s.workspace("ops"), a)
	wantError(t, e, "另有职责")
	brokenRecord(t, next, sessionsFile, func() error { _, e := transfer(next, a); return e })
	_, e = transfer(rejectRecord(t, next, "local/transfer/", 1), a)
	wantError(t, e, errInterrupted.Error())
	s.interrupt("next", "session transfer", Object{"previous": "lead", "confirm": true, "evidence": "handover"}, sessionsFile, 1)
	must(t, lead.require("primary"))
	wantError(t, next.require("primary"), "职责")
	_, e = transfer(next, a)
	must(t, e)
	must(t, next.require("primary"))
	wantError(t, lead.require("primary"), "职责")
	_, e = transfer(next, a)
	wantError(t, e, "变更")
}

func TestHistoryArchiveGuards(t *testing.T) {
	s, w, _ := cleanupFixture(t)
	a := historical{Session: "old", Path: "former", State: "verified", Evidence: "reviewed", Cursor: "turn", Tasks: []string{"1"}, Clear: true}
	_, e := historySession(s.workspace("ops"), a)
	wantError(t, e, "职责")
	brokenRecord(t, w, "local/history.yaml", func() error { _, e := historySession(w, a); return e })
	brokenRecord(t, w, memoryFile, func() error { _, e := historySession(w, a); return e })
	for _, change := range []func(*historical){
		func(x *historical) { x.Session = "../outside" },
		func(x *historical) { x.Evidence = sampleAssignment + "sample-secret" },
		func(x *historical) { x.State = "done" },
		func(x *historical) { x.Revision = 1 },
		func(x *historical) { x.Path = "" },
		func(x *historical) { x.Cursor = "" },
		func(x *historical) { x.Facts = []string{"missing"} },
		func(x *historical) { x.Tasks = []string{"absent"} },
		func(x *historical) { x.State = "archived"; x.Receipt = "receipt" },
		func(x *historical) { x.State = "already_archived" },
		func(x *historical) { x.Session = "lead" },
	} {
		bad := a
		change(&bad)
		_, e := historySession(w, bad)
		wantError(t, e, "")
	}
	_, e = historySession(w, a)
	must(t, e)
	a.Revision = 1
	a.State = "archived"
	a.Path = ""
	a.Receipt = "recorded"
	authorizeArchive(t, w, "old")
	blank := a
	blank.Receipt = "  "
	_, e = historySession(w, blank)
	wantError(t, e, "复核")
	cursor := a
	cursor.Cursor = "other"
	_, e = historySession(w, cursor)
	wantError(t, e, "复核")
	v, e := historySession(w, a)
	must(t, e)
	if v.(historical).Path != "former" {
		t.Fatal("lost original project path")
	}
	a.Revision++
	_, e = historySession(w, a)
	wantError(t, e, "不重复")
}

func TestTaskAllocationAndPrerequisites(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	_, e := reserveTask(s.workspace("ops"), confirmation{Confirm: true})
	wantError(t, e, "职责")
	a := task{ID: "1009", State: "developing", Repos: map[string]*taskRepo{"web": {Branch: "feat/source", Base: "release"}}}
	must(t, a.save(w))
	s.bind("new", "1021")
	brokenRecord(t, w, "local/task-counter.yaml", func() error { _, e := reserveTask(w, confirmation{Confirm: true}); return e })
	brokenRecord(t, w, "tasks/1009/task.yaml", func() error { _, e := reserveTask(w, confirmation{Confirm: true}); return e })
	if s.ok("lead", "task allocate", Object{"confirm": true})["id"] != "1022" {
		t.Fatal("colliding task number")
	}
	must(t, w.save("local/task-counter.yaml", Object{"last": 999999999}))
	_, e = reserveTask(w, confirmation{Confirm: true})
	wantError(t, e, "编号范围")
	b := task{ID: "1022", Depends: []string{a.ID}}
	base, e := w.prerequisite(b, "web", "feat/source")
	must(t, e)
	if base != "release" {
		t.Fatal("lost underlying formal baseline")
	}
	a.Repos["web"].Parked = "locked"
	must(t, a.save(w))
	_, e = w.prerequisite(b, "web", "feat/source")
	wantError(t, e, "尚未就绪")
	b.Depends = []string{"missing"}
	_, e = w.prerequisite(b, "web", "feat/source")
	wantError(t, e, "")
}
