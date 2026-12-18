package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCloseTask(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.create("2", "web")
	a := Object{"id": "1"}
	plan := s.ok("lead", "task close", a)
	if len(plan["blocked"].([]any)) > 0 {
		t.Fatal(plan)
	}
	p := filepath.Join(s.tree("1", "web"), "important.ignored")
	write(t, p, "local user data")
	confirm := Object{"id": "1", "plan": plan["plan"], "confirm": true, "idle": true, "summary": "任务没有后续工作，已核对"}
	s.fail("lead", "task close", confirm)
	if !exists(p) {
		t.Fatal("lost ignored file")
	}
	must(t, os.Remove(p))
	s.ok("lead", "task close", confirm)
	if exists(s.tree("1", "web")) || !exists(s.tree("2", "web")) || !exists(s.file("repos/web")) {
		t.Fatal("wrong cleanup")
	}
	s.fail("lead", "task archived", a)
	done := s.ok("lead", "task archived", Object{"id": "1", "receipts": Object{"dev-1": "mock archived"}})
	if done["state"] != "closed" {
		t.Fatal(done)
	}
	s.ok("lead", "task archived", a)
	d := s.tree("2", "web")
	write(t, filepath.Join(d, "file.txt"), "unpublished")
	gitTest(t, d, "add", ".")
	gitTest(t, d, "commit", "-qm", "unpublished")
	n := s.ok("lead", "task close", Object{"id": "2"})
	if len(n["blocked"].([]any)) == 0 {
		t.Fatal("unpublished branch eligible")
	}
}
func TestReports(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	i := s.ok("lead", "issue put", Object{"id": "bug-1", "title": "标题丢失", "actual": "输出空白"})
	if i["revision"] != float64(1) {
		t.Fatal(i)
	}
	draft := s.ok("lead", "issue draft", Object{"id": "bug-1", "type": "workitem"})
	p := s.file(draft["path"].(string))
	write(t, p, "用户调整")
	next := s.ok("lead", "issue draft", Object{"id": "bug-1"})
	if next["preserved"] != true || content(t, p) != "用户调整" {
		t.Fatal(next)
	}
	s.create("1", "web")
	s.create("2", "web")
	options := []Object{{"task": "2", "rule": "新", "source": "产品", "revision": "2", "proposed_at": "2026-11-01T00:00:00Z", "revised_at": "2026-12-15T00:00:00Z"}, {"task": "1", "rule": "旧", "source": "产品", "revision": "1", "proposed_at": "2026-12-01T00:00:00Z"}}
	report := Object{"scope": "同一业务", "evidence": "规则互斥", "options": options, "type": "requirement"}
	x := s.ok("dev-1", "conflict report", report)
	if x["state"] != "pending" || x["recommended"] != "2" {
		t.Fatal(x)
	}
	a := Object{"id": x["id"], "revision": 1, "choice": "1", "reason": "用户明确沿用原规则"}
	s.fail("lead", "conflict resolve", a)
	a["confirm"] = true
	s.ok("lead", "conflict resolve", a)
	if s.ok("dev-2", "conflict report", report)["choice"] != "1" {
		t.Fatal("lost decision")
	}
	s.ok("lead", "conflict resolve", Object{"id": x["id"], "revision": 2, "retest": "双方验收通过"})
	doc := s.ok("lead", "research write", Object{"topic": "导出"})
	write(t, s.file(doc["path"].(string)), "用户修订")
	s.fail("lead", "research write", Object{"topic": "导出", "content": "旧版", "expected_sha256": doc["sha256"]})
}
