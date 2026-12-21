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
	// These synthetic turns each include an image and two tool calls.
	// Isolate the existing turn-only policy, including its defer behaviour.
	file := s.file(meta + "/workspace.yaml")
	config := strings.Replace(content(t, file), "image_turns: {evaluate: 30, recommend: 60}", "image_turns: {evaluate: 0, recommend: 0}", 1)
	write(t, file, strings.Replace(config, "tools: {evaluate: 2000, recommend: 4000}", "tools: {evaluate: 0, recommend: 0}", 1))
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
	u := check(first, "recommend", true)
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
	check(nil, "none", false)
	check(Object{"signals": []string{"latency"}}, "recommend", true)
	check(Object{"manual": true}, "recommend", true)
	s.ok("lead", "rotation defer", Object{"choice": "reset", "revision": 8, "confirm": true})
	check(Object{"after": "turn-152", "turns": samples(153, 48)}, "strong", true)
	check(Object{"session": "ops", "signals": []string{"quality"}}, "recommend", true)
	check(Object{"session": "review", "signals": []string{"large_history"}}, "none", false)
	check(Object{"session": "troubleshooting", "manual": true}, "recommend", true)
	check(Object{"session": "research", "turns": samples(1, 128)}, "none", false)
	check(Object{"session": "research", "turns": samples(129, 22), "after": "turn-128", "milestone": "M1"}, "recommend", true)
	check(Object{"session": "research", "turns": samples(151, 100), "after": "turn-150"}, "recommend", true)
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
	if c.Cooldown != 50 || c.Primary.Evaluate != 100 || c.Research.Recommend != 300 || c.Metrics.Compactions.Recommend != 20 || content(t, configFile) != old {
		t.Fatal(c)
	}
	write(t, configFile, old+"\nsession_rotation:\n  metrics:\n    compactions: {evaluate: 1}\n    output_chars: {evaluate: 0, recommend: 0}\n")
	x := s.ok("lead", "rotation check", Object{"turns": []turnSample{{ID: "one", Compactions: 1, Characters: 400000}}})
	assertField(t, x, "level", "recommend")
	assertField(t, x, "reason", "compactions")
	hit := x["triggers"].([]any)[0].(Object)
	assertField(t, hit, "evaluate", float64(1))
	assertField(t, hit, "recommend", float64(20))
	assertField(t, x["metrics"].(Object)["output_chars"].(Object), "evaluate", float64(0))
	report := s.ok("lead", "status", nil)["rotation"].(Object)
	assertField(t, report, "enabled", true)
	assertField(t, report["metrics"].(Object)["compactions"].(Object), "evaluate", float64(1))
	write(t, configFile, old+"\nsession_rotation:\n  enabled: false\n  primary: {recommend_after_turns: 180}\n")
	x = s.ok("lead", "rotation check", Object{"signals": []string{"quality"}})
	assertField(t, x, "reason", "manual_only")
	assertField(t, x["policy"].(Object), "evaluate_after_turns", float64(100))
	assertField(t, x["policy"].(Object), "recommend_after_turns", float64(180))
	for _, bad := range []string{"require_confirmation: false", "reminder_cooldown_turns: 0", "operations: {mode: unknown}", "review: {mode: adaptive}", "primary: {recommend_after_turns: 80}",
		"metrics: {images: {evaluate: -1}}", "metrics: {compactions: {recommend: 2}}", "metrics: {tools: {evaluate: 0}}"} {
		write(t, configFile, old+"\nsession_rotation:\n  "+bad+"\n")
		s.fail("lead", "status", nil)
	}
}

func TestRotationMetricBoundaries(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	c := s.workspace("lead").Config.Rotation
	for _, tc := range []struct {
		metric    string
		low, high int
		sample    func(int) rotationUsage
	}{
		{"compactions", 10, 20, func(n int) rotationUsage { return rotationUsage{Compactions: n} }},
		{"tools", 2000, 4000, func(n int) rotationUsage { return rotationUsage{Tools: n} }},
		{"output_chars", 200000, 400000, func(n int) rotationUsage { return rotationUsage{Characters: n} }},
		{"image_turns", 30, 60, func(n int) rotationUsage { return rotationUsage{ImageTurns: n} }},
	} {
		t.Run(tc.metric, func(t *testing.T) {
			adaptive := session{Role: "development"}
			for _, step := range []struct {
				n     int
				level string
			}{
				{tc.low - 1, "none"}, {tc.low, "recommend"}, {tc.high - 1, "recommend"}, {tc.high, "strong"},
			} {
				u := tc.sample(step.n)
				u.Turns = 4
				a := c.advice(adaptive, u, rotationCheck{Milestone: "M"}, "")
				assertField(t, a, "level", step.level)
				assertField(t, a, "prompt", step.level != "none")
				if step.level != "none" {
					assertField(t, a, "reason", tc.metric)
				}
			}
			u := tc.sample(tc.low)
			assertField(t, c.advice(session{Role: "operations"}, u, rotationCheck{Milestone: "M"}, ""), "level", "recommend")
			u.Turns = c.Development.Evaluate
			assertField(t, c.advice(adaptive, u, rotationCheck{}, ""), "reason", "multiple_metrics")
			for _, role := range []string{"troubleshooting", "review"} {
				assertField(t, c.advice(session{Role: role}, tc.sample(tc.high), rotationCheck{}, ""), "level", "none")
			}
		})
	}
}

func TestRotationShortHeavySession(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	testSession(s, "res", "research")
	check := func(input Object) Object { return s.ok("res", "rotation check", input) }
	for _, signal := range []string{"latency", "quality", "large_history"} {
		x := check(Object{"signals": []string{signal}})
		assertField(t, x, "reason", signal)
		assertField(t, x, "prompt", true)
	}
	data := Object{"turns": []turnSample{{ID: "first", Tools: 2000, Compactions: 10}}, "busy": "coding"}
	x := check(data)
	assertField(t, x, "reason", "multiple_metrics")
	assertField(t, x, "prompt", false)
	assertField(t, x, "blocked_by", "coding")
	assertField(t, x, "estimated", true)
	hits := x["triggers"].([]any)
	if len(hits) != 2 {
		t.Fatal(x)
	}
	assertField(t, hits[0].(Object), "metric", "compactions")
	assertField(t, hits[1].(Object), "value", float64(2000))
	assertField(t, check(nil), "prompt", true)
	// The same turn is enriched by a later page. Only the new maximum counts.
	data = Object{"after": "first", "backfill": true, "turns": []turnSample{{ID: "first", Tools: 4000, Compactions: 2}}}
	for range 2 {
		x = check(data)
		assertField(t, x, "level", "strong")
		assertField(t, x, "reason", "tools")
		assertField(t, x["usage"].(Object), "turns", float64(1))
		assertField(t, x["usage"].(Object), "revision", float64(2))
	}
	write(t, s.file(meta+"/state/operations/deployments/build.yaml"), "state: building\n")
	assertField(t, check(nil), "prompt", false)
	status := s.ok("res", "status", nil)["rotation"].(Object)["sessions"].([]any)[0].(Object)
	assertField(t, status, "level", "strong")
	assertField(t, status, "prompt", false)
	write(t, s.file(meta+"/state/operations/deployments/build.yaml"), "state: finished\n")
	s.ok("res", "rotation defer", Object{"choice": "later", "revision": 2, "confirm": true})
	assertField(t, check(Object{"after": "first", "turns": []turnSample{{ID: "second", Images: 80}}}), "level", "none")
	assertField(t, check(Object{"manual": true}), "prompt", true)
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
