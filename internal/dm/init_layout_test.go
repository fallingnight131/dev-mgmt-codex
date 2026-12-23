package dm

import (
	"os"
	"testing"
)

func TestLayoutReview(t *testing.T) {
	s := lab(t)
	for _, name := range []string{".agent/guide.md", ".workspace/settings", ".worktrees/old/AGENTS.md", "worktrees/ucs-11/check", "archives/proof/AGENTS.md", "operations/old/run.sh", "Secrets/AGENTS.md", "unfiled.md", "issues/findings.md"} {
		write(t, s.file(name), "legacy")
	}
	cli := s.ok("lead", "init plan", nil)
	for _, name := range []string{"Secrets/AGENTS.md", "archives/proof/AGENTS.md", ".worktrees/old/AGENTS.md"} {
		if _, found := cli["sources"].(Object)[name]; found {
			t.Fatal("private or obsolete guide indexed", name)
		}
	}
	if len(cli["layout_review"].([]any)) != 9 {
		t.Fatal(cli["layout_review"])
	}
	kept := map[string]string{".agent": "旧脚本保留入口", ".workspace": "待复核", ".worktrees": "已有检出", "worktrees/ucs-11": "项目明确保留的工作树组", "archives": "历史取证", "operations": "待核对动态调用"}
	kept["Secrets"] = "受保护，仅确认保留"
	in := Object{"mode": organizeMode, "retain": kept, "remove_empty": []string{"issues"},
		"moves":   []move{{"issues/findings.md", "docs/research/review.md"}, {"unfiled.md", "docs/reference.md"}},
		"desktop": desktopPlan{Title: "rename", Operations: "skip", History: "keep", Inventory: []string{}}}
	s.fail("lead", "init apply", s.answered(in, nil))
	s.fail("lead", "init apply", s.answered(in, Object{"layout:empty": "replan"}))
	answers := Object{"layout:empty": "remove"}
	s.refused("lead", "init apply", s.answered(in, answers), "layout:retain:")
	for path := range kept {
		answers["layout:retain:"+path] = "retain"
	}
	s.refused("lead", "init apply", s.answered(in, mapsWith(answers, "layout:retain:operations", "replan")), "拆分")
	a := s.answered(in, answers)
	write(t, s.file("issues/new.txt"), "new")
	s.fail("lead", "init apply", a)
	if content(t, s.file("issues/new.txt")) != "new" || !exists(s.file("issues/findings.md")) {
		t.Fatal("overwrote new data")
	}
	must(t, os.Remove(s.file("issues/new.txt")))
	out := s.ok("lead", "init apply", a)
	if out["completion"] != "pending" || exists(s.file("issues")) || !exists(s.file("docs/research/review.md")) {
		t.Fatal(out)
	}
	s.ok("lead", "init sessions", Object{"primary": "lead", "observed_title": primaryTitle, "receipt": "shown", "confirm": true})
	status := s.ok("lead", "status", nil)
	if status["completion"] != "complete" {
		t.Fatal(status)
	}
	if got := status["layout_review"].([]any); len(got) != 7 {
		t.Fatal(got)
	}
	s.ok("lead", "init apply", s.answered(in, Object{"layout:empty": "remove"}))
	write(t, s.file("new-records/file"), "new")
	if s.ok("lead", "status", nil)["completion"] != "pending" {
		t.Fatal("loose items not reported")
	}
}

func TestEmptyCleanupBoundaries(t *testing.T) {
	s := lab(t)
	must(t, os.MkdirAll(s.file("issues"), 0700))
	a := Object{"mode": organizeMode, "remove_empty": []string{"issues"}}
	if s.ok("lead", "init plan", a)["layout_review"].([]any)[0].(Object)["state"] != "empty" {
		t.Fatal("empty not visible")
	}
	for _, name := range []string{"repos", "worktrees", "Secrets", ".agent", "../outside", ".dev-mgmt", "docs/notes", "missing"} {
		s.fail("lead", "init plan", mapsWith(a, "remove_empty", []string{name}))
	}
	for _, name := range []string{"../escape", "docs", "missing"} {
		s.fail("lead", "init plan", mapsWith(a, "retain", map[string]string{name: "reason"}))
	}
	s.fail("lead", "init plan", mapsWith(a, "mode", inPlaceMode))
	s.fail("lead", "init plan", mapsWith(a, "retain", map[string]string{"issues": "retain"}))
	w := s.workspace("lead")
	j := journal{}
	wantError(t, rejectRecord(t, w, journalFile, 1).cleanupEmpty([]string{"issues"}, &j), errInterrupted.Error())
	wantError(t, w.cleanupEmpty([]string{"../escape"}, &j), "")
	write(t, s.file("issues/user.md"), "user")
	wantError(t, w.cleanupEmpty([]string{"issues"}, &j), "停止")
	if content(t, s.file("issues/user.md")) != "user" {
		t.Fatal("removed a non-empty directory")
	}
	write(t, s.file("replacement"), "preserved")
	wantError(t, w.cleanupEmpty([]string{"replacement"}, &j), "停止")
	if content(t, s.file("replacement")) != "preserved" {
		t.Fatal("removed a file")
	}
}
