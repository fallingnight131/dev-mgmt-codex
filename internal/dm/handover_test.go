package dm

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestHandover(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.ok("lead", "task create", Object{"id": "notes", "non_code": true, "title": "待整理事项", "confirm": true})
	in := Object{"session": "original", "state": "verified", "original_path": "workspace", "last_turn": "1", "evidence": "交接记录完整", "tasks": []string{"notes"}, "safe_to_archive": true}
	s.ok("lead", "session history", in)
	in["state"] = "archived"
	in["revision"] = 1
	in["receipt"] = "mock"
	in["last_turn"] = "2"
	s.fail("lead", "session history", in)
	in["last_turn"] = "1"
	s.refused("lead", "session history", in, "未授权")
	authorizeArchive(t, s.workspace("lead"), "original")
	s.ok("lead", "session history", in)
	in["session"] = "lead"
	in["state"] = "verified"
	in["revision"] = 0
	s.fail("lead", "session history", in)
	s.ok("lead", "session bind", Object{"session": Object{"id": "writer", "role": "research"}, "confirm": true})
	create := Object{"id": "page-layout", "repo": "web", "confirm": true}
	s.ok("writer", "experiment create", create)
	p := s.file("worktrees/experiments/page-layout/web")
	runs := s.file("artifacts/experiments/分页/runs")
	if exists(s.file("artifacts/experiments")) {
		t.Fatal("creating a checkout should not create experiment materials")
	}
	first := filepath.Join(runs, "001-原方案", "results", "result.txt")
	second := filepath.Join(runs, "002-重复表头", "results", "result.txt")
	write(t, first, "original")
	write(t, filepath.Join(p, "result.txt"), "test")
	create["evidence"] = "分页对比及复现步骤已保存"
	s.fail("writer", "experiment close", create)
	must(t, os.MkdirAll(filepath.Dir(second), 0700))
	must(t, os.Rename(filepath.Join(p, "result.txt"), second))
	s.ok("writer", "experiment close", create)
	if exists(p) {
		t.Fatal("left experiment")
	}
	if content(t, first) != "original" || content(t, second) != "test" {
		t.Fatal("closing the checkout changed retained results")
	}
	s.ok("newlead", "session transfer", Object{"previous": "lead", "confirm": true, "evidence": "已交接"})
	s.fail("lead", "session bind", Object{"session": Object{"id": "writer2", "role": "research"}, "confirm": true})
}
func TestRetention(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	for i := 1; i <= 8; i++ {
		name := fmt.Sprintf("page-%d", i)
		write(t, s.file("demo.txt"), name)
		s.ok("dev-1", "artifact save", Object{"task": "1", "id": name, "source": "demo", "scene": "标题页", "reviewed": true, "files": []string{"demo.txt"}, "keep": i == 1})
	}
	a := s.ok("lead", "artifact cleanup", nil)
	if len(a["candidates"].([]any)) != 2 {
		t.Fatal(a)
	}
	s.ok("lead", "issue put", Object{"id": "bug", "title": "第二版", "actual": "截断", "artifacts": []string{"page-2"}})
	s.fail("lead", "artifact cleanup", Object{"plan": a["plan"], "confirm": true})
	b := s.ok("lead", "artifact cleanup", nil)
	if len(b["candidates"].([]any)) != 1 {
		t.Fatal(b)
	}
	r := s.ok("lead", "artifact cleanup", Object{"plan": b["plan"], "confirm": true})
	if r["removed"].([]any)[0] != "page-3" {
		t.Fatal("removed wrong version")
	}
	s.fail("lead", "artifact deliver", Object{"id": "page-3", "confirm": true})
	s.ok("lead", "artifact deliver", Object{"id": "page-2", "confirm": true})
}
