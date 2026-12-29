package dm

import (
	"strings"
	"testing"
)

func TestUpgradeTaskTemplate(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.ok("lead", "session bind", Object{"session": Object{"id": "writer", "role": "task", "task": "1"}, "confirm": true})
	s.ok("lead", "task create", Object{"id": "1", "title": "先核实", "confirm": true})
	s.ok("writer", "task result", s.resultRequest("1"))
	oldTask := content(t, s.file(meta+"/tasks/1/task.yaml"))
	path := s.file("AGENTS.md")
	if s.ok("lead", "workspace upgrade", nil)["eligible"] != false {
		t.Fatal("unexpected eligibility")
	}
	// Reconstruct only the changed paragraph of the v0.14–0.15 seed.
	prefix, _, ok := strings.Cut(instructions, "收到 Issue")
	_, tail, ok2 := strings.Cut(instructions, "\n\n结束任务先用")
	if !ok || !ok2 {
		t.Fatal("check current template")
	}
	old := prefix + "收到 Issue 或 Work Item 时核对归属并弹框确认。仅在用户要求新建任务时，用同一弹框确认类型和任务名。类型只列开发任务、调研任务，按意图排序。沿用用户给的名称或建议一个，可直接改名。两项确认后，调研不建开发分支，开发先查高度相关的调研，单独确认代码基线。开发分支用英文名，用 task plan 核对起点，弹框让用户选推荐基线、获取最新基线或自行输入。派生开发任务用 task sources 定位，task plan 带 from_task，确认来源版本。子任务可独立推送，合入前复核依赖。\n\n结束任务先用" + tail
	write(t, path, old)
	if !s.workspace("lead").hasSeedInstructions() || s.ok("lead", "status brief", nil)["upgrade"] == nil {
		t.Fatalf("unrecognized previous template %d %s", len(old), digest([]byte(old)))
	}
	s.fail("writer", "workspace upgrade", nil)
	p := s.ok("lead", "workspace upgrade", nil)
	if p["eligible"] != true || p["instructions"] != instructions || content(t, path) != old {
		t.Fatal(p)
	}
	in := Object{"confirm": true, "plan": "wrong"}
	s.fail("lead", "workspace upgrade", in)
	in["plan"] = p["plan"]
	edited := strings.Replace(old, "开发任务", "测试任务", 1)
	write(t, path, edited)
	s.fail("lead", "workspace upgrade", in)
	if content(t, path) != edited || s.ok("lead", "workspace upgrade", nil)["eligible"] != false {
		t.Fatal("overwrote team rules")
	}
	write(t, path, old)
	s.ok("lead", "workspace upgrade", in)
	if content(t, path) != instructions || content(t, s.file(meta+"/tasks/1/task.yaml")) != oldTask || s.ok("lead", "status brief", nil)["upgrade"] != nil {
		t.Fatal("migration was not minimal")
	}
}
