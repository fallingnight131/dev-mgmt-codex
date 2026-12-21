package dm

import (
	"os"
	"strings"
	"testing"
)

func TestWorkspaceAudit(t *testing.T) {
	s := lab(t)
	write(t, s.file("original.log"), "keep")
	setupRepos(s, "web")
	s.create("1001", "web")
	write(t, s.file(".env.private.log"), "private")
	for _, name := range []string{"Web-cache.err.log", ".pnpm-store/something", "db.sqlite", "other-folder/a.tmp", "Secrets/top-secret.log", ".env.local", "worktrees/tasks/1001/web/instance.log"} {
		write(t, s.file(name), "SENSITIVE_BODY")
	}
	s.fail("outsider", "workspace audit", nil)
	for _, who := range []string{"ops", "lead"} {
		s.fail(who, "workspace audit", Object{"baseline": true, "confirm": who == "ops"})
	}
	before := s.ok("lead", "workspace audit", nil)
	assertField(t, before, "has_baseline", true)
	if len(before["items"].([]any)) != 5 {
		t.Fatal(before)
	}
	deep := s.ok("lead", "workspace audit", Object{"deep": true, "task": "1001"})
	if len(deep["items"].([]any)) != 7 {
		t.Fatal(deep)
	}
	found := map[string]string{}
	for _, row := range deep["items"].([]any) {
		item := row.(Object)
		found[item["path"].(string)] = item["state"].(string)
	}
	if found["Web-cache.err.log"] != "new" || found["original.log"] != "existing" || found["other-folder/a.tmp"] == "" || found["Secrets/top-secret.log"] != "" {
		t.Fatal(found)
	}
	if strings.Contains(content(t, s.file(meta+"/"+auditBaseline)), "original.log") || content(t, s.file("original.log")) != "keep" {
		t.Fatal("baseline exposed or changed input")
	}
	plan := s.ok("lead", "task close", Object{"id": "1001"})
	if plan["audit"] == nil {
		t.Fatal("missing close inspection")
	}
	s.ok("lead", "workspace audit", Object{"baseline": true, "confirm": true})
	s.fail("lead", "workspace audit", Object{"task": "bad"})
	must(t, os.Rename(s.file(meta+"/"+auditBaseline), s.file("old-list")))
	assertField(t, s.ok("lead", "workspace audit", nil), "has_baseline", false)
	write(t, s.file(meta+"/"+auditBaseline), "[")
	if s.workspace("lead").auditSummary("").Warning == "" {
		t.Fatal("damage hidden")
	}
}
