package dm

import (
	"fmt"
	"path/filepath"
	"strings"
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
func samples(start, n int) []turnSample {
	var events []turnSample
	for i := start; i < start+n; i++ {
		events = append(events, turnSample{ID: fmt.Sprintf("turn-%03d", i), Tools: 2, Characters: 10, Images: 1})
	}
	return events
}
func TestRotationPolicy(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	for _, role := range []string{"research", "review", "troubleshooting"} {
		testSession(s, role, role)
	}
	check := func(a Object, level string, prompt bool) Object {
		t.Helper()
		result := s.ok("lead", "rotation check", a)
		assertField(t, result, "level", level)
		assertField(t, result, "prompt", prompt)
		return result["usage"].(Object)
	}
	first := Object{"turns": samples(1, 100), "complete": true}
	u := check(first, "evaluate", false)
	assertField(t, u, "revision", float64(1))
	assertField(t, u, "tools", float64(200))
	if _, ok := u["seen"]; ok {
		t.Fatal("returned a history of IDs")
	}
	s.fail("lead", "rotation check", first)
	u = check(Object{"after": "turn-100", "turns": samples(99, 4), "milestone": "M1"}, "recommend", true)
	assertField(t, u, "turns", float64(102))
	assertField(t, u, "output_chars", float64(1020))
	assertField(t, u, "images", float64(102))
	s.fail("lead", "rotation defer", Object{"choice": "stage", "revision": 1, "confirm": true})
	s.ok("lead", "rotation defer", Object{"choice": "stage", "revision": 2, "confirm": true})
	check(Object{"milestone": "M1", "after": "turn-102"}, "none", false)
	check(Object{"milestone": "M2", "after": "turn-102"}, "recommend", true)
	later := s.ok("lead", "rotation defer", Object{"choice": "later", "revision": 4, "confirm": true})
	assertField(t, later, "remind_after", float64(152))
	check(Object{"after": "turn-102", "turns": samples(103, 49)}, "none", false)
	check(Object{"after": "turn-151", "turns": samples(152, 1), "busy": "coding"}, "recommend", false)
	check(nil, "recommend", true)
	s.ok("lead", "rotation defer", Object{"choice": "mute", "revision": 7, "confirm": true})
	check(Object{"signals": []string{"latency"}}, "none", false)
	check(Object{"manual": true}, "recommend", true)
	s.ok("lead", "rotation defer", Object{"choice": "reset", "revision": 8, "confirm": true})
	check(Object{"after": "turn-152", "turns": samples(153, 48)}, "strong", true)
	check(Object{"session": "ops", "signals": []string{"quality"}}, "recommend", true)
	check(Object{"session": "review", "signals": []string{"large_history"}}, "none", false)
	check(Object{"session": "troubleshooting", "manual": true}, "recommend", true)
	check(Object{"session": "research", "turns": samples(1, 128)}, "none", false)
	check(Object{"session": "research", "turns": samples(129, 22), "after": "turn-128", "milestone": "M1"}, "evaluate", false)
	check(Object{"session": "research", "turns": samples(151, 100), "after": "turn-150"}, "evaluate", false)
	check(Object{"session": "research", "turns": samples(251, 50), "after": "turn-250"}, "strong", true)
	for _, a := range []Object{{"session": "unknown"}, {"milestone": "../x"}, {"signals": []string{"age"}}, {"turns": samples(1, 129)}, {"turns": []turnSample{{ID: "turn-1", Images: -1}}, "after": "turn-200"}} {
		s.fail("lead", "rotation check", a)
	}
	s.fail("ops", "rotation check", Object{"session": "lead"})
	s.fail("ops", "rotation defer", Object{"choice": "stage"})
	s.fail("ops", "rotation defer", Object{"confirm": true, "choice": "other"})
	s.fail("ops", "rotation defer", Object{"session": "lead", "confirm": true, "choice": "later"})
	st := s.ok("lead", "status", nil)
	if len(st["rotation"].(Object)["sessions"].([]any)) != 5 {
		t.Fatal(st)
	}
	st = s.ok("ops", "status", nil)
	if len(st["rotation"].(Object)["sessions"].([]any)) != 1 {
		t.Fatal(st)
	}
	write(t, s.file(meta+"/"+acceptanceFile), "active: {id: group1}\n")
	check(nil, "strong", false)
	assertField(t, s.ok("lead", "status", nil)["rotation"].(Object)["sessions"].([]any)[0].(Object), "blocked_by", "acceptance")
}
func TestRotationConfiguration(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	configFile := s.file(meta + "/workspace.yaml")
	original := content(t, configFile)
	// Old workspaces inherit only missing fields. Never rewrite their config.
	old := strings.Split(original, "session_rotation:")[0] + "preview:" + strings.SplitN(original, "preview:", 2)[1]
	write(t, configFile, old)
	c := s.workspace("lead").Config.Rotation
	if c.Cooldown != 50 || c.Primary.Evaluate != 100 || c.Research.Recommend != 300 || content(t, configFile) != old {
		t.Fatal(c)
	}
	write(t, configFile, old+"\nsession_rotation:\n  enabled: false\n  primary: {recommend_after_turns: 180}\n")
	x := s.ok("lead", "rotation check", Object{"signals": []string{"quality"}})
	assertField(t, x, "reason", "manual_only")
	assertField(t, x["policy"].(Object), "evaluate_after_turns", float64(100))
	assertField(t, x["policy"].(Object), "recommend_after_turns", float64(180))
	for _, bad := range []string{"require_confirmation: false", "reminder_cooldown_turns: 0", "operations: {mode: unknown}", "review: {mode: adaptive}", "primary: {recommend_after_turns: 80}"} {
		write(t, configFile, old+"\nsession_rotation:\n  "+bad+"\n")
		s.fail("lead", "status", nil)
	}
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
	for _, cmd := range []string{"ops plan", "ops apply", "preview watch", "preview refresh", "preview stop"} {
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
