package dm

import (
	"path/filepath"
	"testing"
)

func assertField(t *testing.T, v Object, k string, want any) {
	t.Helper()
	if v[k] != want {
		t.Fatalf("%s=%v, expected %v: %v", k, v[k], want, v)
	}
}
func testSession(s sandbox, id, role string) {
	s.t.Helper()
	s.ok("lead", "session bind", Object{"session": session{ID: id, Role: role, Title: role}, "confirm": true})
}
func TestOperationsRoute(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	a := Object{"request": "启动自建数据库版", "existing": "数据库已运行，API 正在编译"}
	assertField(t, s.ok("lead", "ops route", a), "state", "unbound")
	must(t, s.workspace("lead").runtimeOwner())
	testSession(s, "ops", "operations")
	s.ok("lead", "task create", Object{"id": "1001", "title": "自建数据库版", "non_code": true, "confirm": true})
	a["task"] = "1001"
	x := s.ok("lead", "ops route", a)
	for k, v := range (Object{"target": "ops", "request": a["request"], "existing": a["existing"], "task": "1001", "requires_send_permission": true, "state": "dispatch", "may_execute": false}) {
		assertField(t, x, k, v)
	}
	for _, cmd := range []string{"ops plan", "ops apply", "preview watch", "preview stop"} {
		s.refused("lead", cmd, nil, "OPERATIONS_REQUIRED")
	}
	assertField(t, s.ok("ops", "ops route", a), "state", "execute")
	must(t, s.workspace("ops").runtimeOwner())
	s.fail("lead", "ops route", Object{"request": "启动", "task": "missing"})
	s.fail("lead", "ops route", nil)
	s.fail("unknown", "ops route", a)
	s.fail("lead", "ops route", Object{"request": "启动", "existing": sampleAssignment + "not-for-logging"})
	if exists(filepath.Join(s.dir, meta, "local", "messages")) {
		t.Fatal("routing claimed a message was sent")
	}
}
