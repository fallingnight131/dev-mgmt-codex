package dm

import "testing"

func authorizeArchive(t *testing.T, w *workspace, ids ...string) {
	t.Helper()
	p := desktopPlan{Title: "keep", Operations: "skip", History: "archive_verified", Inventory: ids}
	_, err := initSessions(w, desktopInput{Plan: &p, Primary: w.Actor, Confirm: true})
	must(t, err)
}

func TestDesktopHandover(t *testing.T) {
	s := lab(t)
	inspection := s.ok("lead", "init plan", nil)
	if inspection["mode_question"].(Object)["options"].([]any)[0] != organizeMode {
		t.Fatal(inspection)
	}
	for i, first := range []string{"rename", "bind", "archive_verified"} {
		if inspection["session_questions"].([]any)[i].(Object)["options"].([]any)[0] != first {
			t.Fatal(i)
		}
	}
	p := desktopPlan{Title: "rename", Operations: "bind", History: "archive_verified", Inventory: []string{"previous", "old2", "working", "saved"}}
	a := Object{"mode": organizeMode, "desktop": p}
	req := s.answered(a, nil)
	changed := p
	changed.History = "keep"
	s.refused("lead", "init apply", mapsWith(req, "desktop", changed), "STALE_PLAN")
	if exists(s.file(meta)) {
		t.Fatal("changed scope was applied")
	}
	j := s.ok("lead", "init apply", req)
	out := j["desktop"].(Object)
	if out["primary"] != "lead" || out["state"] != "pending" || out["title_verified"] != false || out["operations_pending"] != true || len(out["history"].(Object)["to_review"].([]any)) != 4 {
		t.Fatal(out)
	}
	proof := Object{"primary": "lead", "observed_title": primaryTitle, "receipt": "client title read back", "confirm": true}
	s.fail("other", "init sessions", proof)
	s.fail("lead", "init sessions", mapsWith(proof, "primary", "other"))
	s.fail("lead", "init sessions", mapsWith(proof, "observed_title", "初始化开发管理"))
	s.fail("lead", "init sessions", mapsWith(proof, "receipt", ""))
	s.fail("lead", "init sessions", mapsWith(proof, "confirm", false))
	s.ok("lead", "init sessions", proof)
	s.ok("lead", "session bind", Object{"session": session{ID: "ops", Role: "operations"}, "confirm": true})
	old := Object{"session": "previous", "original_path": "project", "state": "verified", "last_turn": "t", "safe_to_archive": true, "evidence": "transferred"}
	s.ok("lead", "session history", old)
	s.ok("lead", "session history", Object{"session": "old2", "state": "verified", "original_path": "project", "last_turn": "5", "evidence": "needs review"})
	s.ok("lead", "session history", Object{"session": "working", "state": "blocked", "original_path": "project", "evidence": "in progress"})
	s.ok("lead", "session history", Object{"session": "saved", "state": "already_archived", "original_path": "project", "last_turn": "2", "evidence": "previously archived", "receipt": "history"})
	out = s.ok("lead", "status", nil)["desktop"].(Object)
	h := out["history"].(Object)
	if out["title_verified"] != true || out["operations_pending"] != false || len(h["ready_to_archive"].([]any)) != 1 || len(h["already_archived"].([]any)) != 1 || len(h["blocked"].([]any)) != 2 {
		t.Fatal(out)
	}
	old["state"], old["revision"], old["receipt"] = "archived", 1, "client history"
	s.ok("lead", "session history", old)
	s.fail("lead", "session history", old)
	more := Object{"session": "new-id", "original_path": "project", "state": "verified", "last_turn": "1", "safe_to_archive": true, "evidence": "done"}
	s.ok("lead", "session history", more)
	more["state"], more["revision"], more["receipt"] = "archived", 1, "must not be accepted"
	s.refused("lead", "session history", more, "未授权")
	p.History, p.Selected = "selected", []string{"previous"}
	proof["desktop"] = p
	s.ok("lead", "init sessions", proof)
	s.ok("lead", "session history", Object{"session": "working", "revision": 1, "state": "verified", "last_turn": "6", "evidence": "done"})
	done := s.ok("lead", "init sessions", nil)
	h = done["history"].(Object)
	if done["state"] != "complete" || len(h["retained"].([]any)) != 2 || len(h["archived"].([]any)) != 1 {
		t.Fatal(done)
	}
	s.ok("next", "session transfer", Object{"previous": "lead", "confirm": true, "evidence": "transfer"})
	if s.ok("next", "init sessions", nil)["state"] != "needs_choices" {
		t.Fatal("granted stale authority")
	}
}

func TestDesktopChoiceValidation(t *testing.T) {
	s := lab(t)
	p := desktopPlan{Title: "keep", Operations: "skip", History: "keep", Inventory: []string{}}
	good := Object{"mode": freshMode, "desktop": p}
	s.fail("lead", "init plan", mapsWith(good, "operations_session", "lead"))
	s.fail("other", "init apply", s.answered(good, nil))
	if exists(s.file(meta)) {
		t.Fatal("another session used the plan")
	}
	for _, ids := range [][]string{nil, {"lead"}, {"x", "x"}, {"../invalid"}} {
		bad := p
		bad.Inventory = ids
		s.fail("lead", "init plan", mapsWith(good, "desktop", bad))
	}
	bad := p
	bad.History = "selected"
	bad.Selected = []string{"x"}
	s.fail("lead", "init plan", mapsWith(good, "desktop", bad))
	bad.Selected = nil
	s.fail("lead", "init plan", mapsWith(good, "desktop", bad))
	s.fail("lead", "init plan", mapsWith(good, "operations_session", "ops"))
	s.ok("lead", "init apply", s.answered(Object{"mode": freshMode}, nil))
	if s.ok("lead", "init sessions", nil)["state"] != "needs_choices" {
		t.Fatal("silent completion")
	}
	proof := Object{"primary": "lead", "observed_title": "实际标题", "receipt": "client", "confirm": true}
	s.fail("lead", "init sessions", proof)
	s.fail("lead", "init sessions", mapsWith(proof, "desktop", bad))
	ok := s.ok("lead", "init sessions", mapsWith(proof, "desktop", p))
	if ok["state"] != "complete" || ok["observed_title"] != "实际标题" {
		t.Fatal(ok)
	}
	w := s.workspace("lead")
	brokenRecord(t, w, desktopFile, func() error { _, e := initSessions(w, desktopInput{}); return e })
	brokenRecord(t, w, "local/history.yaml", func() error { _, e := initSessions(w, desktopInput{}); return e })
	brokenRecord(t, w, sessionsFile, func() error { _, e := initSessions(w, desktopInput{}); return e })
	_, e := initSessions(rejectRecord(t, w, desktopFile, 1), desktopInput{Plan: &p, Primary: "lead", Confirm: true})
	wantError(t, e, errInterrupted.Error())
}
