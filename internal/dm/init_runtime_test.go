package dm

import (
	"os"
	"strings"
	"testing"
)

func handoffFixture(t *testing.T) (sandbox, Object, Object) {
	t.Helper()
	s := lab(t)
	s.initProject(Object{"operations_session": "operator"})
	write(t, s.file("demo-local/.env"), "confidential example")
	write(t, s.file("demo-local/nginx.conf"), "listen 8080;")
	write(t, s.file("demo-local/compose.yaml"), "services:\n  web:\n    volumes:\n      - ./nginx.conf:/etc/nginx/nginx.conf:ro\n")
	write(t, s.file("demo-local/verify.py"), "source = '../snapshots/one'\n")
	write(t, s.file("snapshots/one"), "untouched")
	write(t, s.file("README.md"), "see demo-local/compose.yaml\n")
	req := Object{"reorganize": true, "moves": []move{{"demo-local", localRuntime + "demo-local"}, {"snapshots", localSnapshots + "baseline"}},
		"runtime": runtimeHandoff{Kind: "compose", Services: []string{"web"}, Offline: "service stopped and writes drained", Bindings: "config bind and snapshot", Verify: "check mounts, config and readiness", Rollback: "stop, restore old paths, verify"}}
	initial := s.ok("lead", "init plan", req)
	links, ok := initial["layout_plan"].(Object)["suggested_path_updates"].([]any)
	if !ok || len(links) != 2 || links[0].(Object)["to"] != localRuntime+"demo-local/compose.yaml" || links[1].(Object)["to"] != "../../snapshots/baseline/one" {
		t.Fatal("missing exact paths", links)
	}
	req["path_updates"] = links
	return s, req, Object{"paths:update": "update", "layout:local": "move", "layout:runtime": "move"}
}

func (s sandbox) runtimeDecision(actor, action string) Object {
	s.t.Helper()
	return Object{"action": action, "evidence": "mount source, health and data checked", "plan": s.ok(actor, "init runtime", nil)["plan"], "confirm": true}
}

func TestLayoutRuntimeHandoff(t *testing.T) {
	s, req, answers := handoffFixture(t)
	s.fail("lead", "init runtime", s.runtimeDecision("lead", "verify"))
	plan := s.answered(req, answers)
	s.refused("other", "init apply", plan, "职责")
	changed := mapsWith(answers, "layout:runtime", "replan")
	s.refused("lead", "init apply", mapsWith(plan, "answers", changed), "重新计划")
	out := s.ok("lead", "init apply", plan)
	if out["runtime"].(Object)["state"] != "verify" || exists(s.file("demo-local")) || content(t, s.file(localRuntime+"demo-local/verify.py")) != "source = '../../snapshots/baseline/one'\n" ||
		content(t, s.file(localSnapshots+"baseline/one")) != "untouched" || !strings.Contains(content(t, s.file(localRuntime+"demo-local/compose.yaml")), "./nginx.conf:") ||
		content(t, s.file(localRuntime+"demo-local/.env")) != "confidential example" || strings.Contains(content(t, s.file(meta+"/"+journalFile)), "confidential example") {
		t.Fatal(out)
	}
	if s.ok("lead", "status", nil)["completion"] != "pending" {
		t.Fatal("claimed completion without verification")
	}
	s.refused("lead", "init plan", nil, "INIT_RUNTIME_PENDING")
	s.fail("other", "init runtime", nil)
	s.fail("operator", "init runtime", s.runtimeDecision("operator", "rollback"))
	approve := s.runtimeDecision("operator", "verify")
	s.fail("operator", "init runtime", mapsWith(approve, "evidence", ""))
	s.fail("operator", "init runtime", mapsWith(approve, "plan", "unrelated"))
	write(t, s.file("README.md"), "edited")
	s.refused("operator", "init runtime", approve, "引用已变")
	write(t, s.file("README.md"), "see "+localRuntime+"demo-local/compose.yaml\n")
	write(t, s.file("demo-local/reused"), "new")
	s.refused("operator", "init runtime", approve, "位置不符")
	must(t, os.Rename(s.file("demo-local"), s.file("saved")))
	result := s.ok("operator", "init runtime", approve)["runtime"].(Object)
	if result["state"] != "verified" || result["actor"] != "operator" {
		t.Fatal(result)
	}
	s.fail("operator", "init runtime", approve)
	s.ok("lead", "init plan", Object{"reorganize": true})
}

func TestLayoutRuntimeSharedGuide(t *testing.T) {
	s, req, answers := handoffFixture(t)
	write(t, s.file("exports/demo.zip"), "export")
	write(t, s.file("README.md"), "exports/demo.zip\nsee demo-local/compose.yaml\n")
	export := Object{"reorganize": true, "moves": []move{{"exports/demo.zip", "artifacts/exports/demo.zip"}}}
	export["path_updates"] = s.ok("lead", "init plan", export)["layout_plan"].(Object)["suggested_path_updates"]
	s.ok("lead", "init apply", s.answered(export, Object{"paths:update": "update"}))
	w := s.workspace("lead")
	receipt := func() string {
		var j journal
		must(t, w.read(journalFile, &j))
		return j.Updates["README.md"]
	}
	prior := receipt()
	s.ok("lead", "init apply", s.answered(req, answers))
	if prior == "" || receipt() == prior {
		t.Fatal("expected two different guide revisions")
	}
	s.interrupt("lead", "init runtime", s.runtimeDecision("lead", "rollback"), journalFile, 2)
	s.ok("lead", "init runtime", s.runtimeDecision("lead", "rollback"))
	if receipt() != prior || content(t, s.file("README.md")) != "artifacts/exports/demo.zip\nsee demo-local/compose.yaml\n" {
		t.Fatal("rollback lost previous links or receipt")
	}
	s.ok("lead", "init apply", s.answered(req, answers))
	s.ok("operator", "init runtime", s.runtimeDecision("operator", "verify"))
	if receipt() == prior || content(t, s.file("README.md")) != "artifacts/exports/demo.zip\nsee "+localRuntime+"demo-local/compose.yaml\n" {
		t.Fatal("verification lost links or receipt")
	}
}

func TestLayoutRuntimeInterruptedRollback(t *testing.T) {
	for _, phase := range []string{"partial", "verify", "rollback"} {
		t.Run(phase, func(t *testing.T) {
			s, req, answers := handoffFixture(t)
			input := s.answered(req, answers)
			if phase == "partial" {
				// Process dies after the first rename and before the verified journal write.
				s.interrupt("lead", "init apply", input, journalFile, 3)
				if !exists(s.file(localRuntime+"demo-local/compose.yaml")) || !exists(s.file("snapshots/one")) {
					t.Fatal("wrong crash point")
				}
				s.fail("lead", "init runtime", s.runtimeDecision("lead", "verify"))
			} else {
				s.ok("lead", "init apply", input)
				if phase == "rollback" {
					s.interrupt("lead", "init runtime", s.runtimeDecision("lead", "rollback"), journalFile, 2)
					if s.ok("lead", "init runtime", nil)["runtime"].(Object)["state"] != "rolling_back" {
						t.Fatal("lost checkpoint")
					}
				} else {
					user := s.file("README.md")
					write(t, user, "manual changes")
					s.refused("lead", "init runtime", s.runtimeDecision("lead", "rollback"), "已有其他改动")
					if content(t, user) != "manual changes" || !exists(s.file(localRuntime+"demo-local/.env")) {
						t.Fatal("overwrite during rollback")
					}
					write(t, user, "see "+localRuntime+"demo-local/compose.yaml\n")
					write(t, s.file("snapshots/new"), "new")
					s.refused("lead", "init runtime", s.runtimeDecision("lead", "rollback"), "重名")
					must(t, os.Rename(s.file("snapshots"), s.file("preserve")))
				}
			}
			outcome := s.ok("lead", "init runtime", s.runtimeDecision("lead", "rollback"))
			if outcome["runtime"].(Object)["state"] != "rolled_back" || exists(s.file(localRuntime+"demo-local")) || content(t, s.file("demo-local/verify.py")) != "source = '../snapshots/one'\n" || content(t, s.file("README.md")) != "see demo-local/compose.yaml\n" || content(t, s.file("snapshots/one")) != "untouched" || content(t, s.file("demo-local/.env")) != "confidential example" {
				t.Fatal(outcome)
			}
			s.ok("lead", "init apply", s.answered(req, answers))
		})
	}
}

func TestLayoutRuntimePreflight(t *testing.T) {
	s, req, answers := handoffFixture(t)
	bare := mapsWith(req, "runtime", nil)
	s.refused("lead", "init apply", s.answered(bare, answers), "INIT_LAYOUT_BLOCKED")
	s.fail("lead", "init plan", mapsWith(req, "runtime", runtimeHandoff{Kind: "native"}))
	s.fail("lead", "init plan", mapsWith(req, "reorganize", false))
	s.fail("lead", "init plan", mapsWith(req, "retain", map[string]string{"README.md": "old"}))
	write(t, s.file("note.md"), "note")
	s.fail("lead", "init plan", mapsWith(req, "moves", append(req["moves"].([]move), move{"note.md", "docs/note.md"})))
	raw := content(t, s.file("demo-local/verify.py"))
	write(t, s.file("demo-local/verify.py"), raw+"existing = '../../snapshots/baseline/one'\n")
	s.refused("lead", "init plan", req, "精确回退")
	write(t, s.file("demo-local/verify.py"), raw)
	w := s.workspace("lead")
	release, e := w.lock("preview-watch")
	must(t, e)
	s.refused("lead", "init apply", s.answered(req, answers), "BUSY")
	release()
	must(t, w.save(endpointsFile, runtimeStatus{Version: "running"}))
	s.refused("lead", "init apply", s.answered(req, answers), "原方案")
	must(t, w.save(endpointsFile, runtimeStatus{}))
	fixtureTools(t, "docker")
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("DOCKER_CONTEXT", "")
	req["containers"] = true
	t.Setenv("DM_TEST_ROWS", "web|running|demo|web|"+s.file("demo-local"))
	s.refused("lead", "init apply", s.answered(req, answers), "活动容器")
	t.Setenv("DM_TEST_ROWS", "web|exited|demo|web|"+s.file("demo-local"))
	input := s.answered(req, answers)
	t.Setenv("DOCKER_HOST", "ssh://example.invalid")
	s.refused("lead", "init apply", input, "STALE_PLAN")
	s.refused("lead", "init apply", s.answered(req, answers), "无法核对")
	if exists(s.file(localRuntime+"demo-local")) || !exists(s.file("demo-local/.env")) {
		t.Fatal("moved before clearance")
	}
}
