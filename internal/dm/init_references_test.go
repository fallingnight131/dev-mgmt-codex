package dm

import (
	"os"
	"strings"
	"testing"
)

func linkFixture(t *testing.T) (sandbox, Object) {
	s := lab(t)
	write(t, s.file(".agent/运维/init.ps1"), "Write-Host ready\r\n")
	write(t, s.file("AGENTS.md"), "原有规则\r\n& '.\\.agent\\运维\\init.ps1'\r\n")
	write(t, s.file("issues/note.md"), "[团队规则](../AGENTS.md)\n")
	write(t, s.file("README.md"), "see [note](issues/note.md#abc) or [again](issues/note.md)\n")
	return s, Object{
		"mode":  organizeMode,
		"moves": []move{{".agent/运维/init.ps1", meta + "/operations/scripts/init.ps1"}, {"issues/note.md", "docs/research/new/note.md"}},
		"path_updates": []pathUpdate{
			{File: "AGENTS.md", From: `.\.agent\运维\init.ps1`, To: `.\.dev-mgmt\operations\scripts\init.ps1`, Count: 1, WorkspaceRelative: true},
			{File: "issues/note.md", From: "../AGENTS.md", To: "../../../AGENTS.md", Count: 1},
			{File: "README.md", From: "issues/note.md", To: "docs/research/new/note.md", Count: 2},
		}}
}

func TestReferenceMigration(t *testing.T) {
	s, in := linkFixture(t)
	input := s.answered(in, Object{"paths:update": "update"})
	s.refused("lead", "init apply", mapsWith(input, "answers", nil), "INIT_CHOICE_REQUIRED")
	s.refused("lead", "init apply", mapsWith(input, "answers", Object{"paths:update": "replan"}), "重新核对")
	if exists(s.file(meta)) || !exists(s.file("issues/note.md")) {
		t.Fatal("unconfirmed edit")
	}
	write(t, s.file("README.md"), "new\n"+content(t, s.file("README.md")))
	s.refused("lead", "init apply", input, "STALE_PLAN")
	s.ok("lead", "init apply", s.answered(in, Object{"paths:update": "update"}))
	if content(t, s.file("AGENTS.md")) != "原有规则\r\n& '.\\.dev-mgmt\\operations\\scripts\\init.ps1'\r\n" || content(t, s.file("docs/research/new/note.md")) != "[团队规则](../../../AGENTS.md)\n" || content(t, s.file(meta+"/operations/scripts/init.ps1")) != "Write-Host ready\r\n" || !strings.HasPrefix(content(t, s.file("README.md")), "new\nsee [note](docs/research/new/note.md#abc)") {
		t.Fatal("path migration changed other content")
	}
	if ch := s.ok("lead", "status", nil)["conventions"].(Object)["changed"]; ch != nil {
		t.Fatal(ch)
	}
	s.ok("lead", "init apply", s.answered(in, nil))
	if exists(s.file("issues/note.md")) {
		t.Fatal("replay")
	}
}

func TestReferencePlanGuards(t *testing.T) {
	s, in := linkFixture(t)
	w := s.workspace("lead")
	old := in["path_updates"].([]pathUpdate)[2]
	for _, bad := range []string{"Secrets/key", "../outside", "./.dev-mgmt/local/secrets", "docs/missing", "../../.git/config", "random", "", "\n"} {
		item := old
		item.To = bad
		s.fail("lead", "init plan", mapsWith(in, "path_updates", []pathUpdate{item}))
	}
	s.fail("lead", "init plan", mapsWith(in, "moves", nil))
	s.fail("lead", "init plan", mapsWith(in, "moves", []move{{"issues/note.md", meta + "/local/keys"}}))
	write(t, s.file("Secrets/no.md"), "test")
	s.fail("lead", "init plan", mapsWith(in, "moves", []move{{"Secrets/no.md", "docs/foo.md"}}))
	s.fail("lead", "init plan", mapsWith(in, "rules", []string{"Secrets/no.md"}))
	if len(s.ok("lead", "init plan", nil)["sources"].(Object)) != 2 {
		t.Fatal("private guide indexed")
	}
	s.repo("app", "main")
	write(t, s.file("repos/app/stuff.md"), "issues/note.md")
	write(t, s.file("binary.md"), "test\x00")
	for _, bad := range []string{"../outside.md", "binary.md", "AGENTS.md/fail.txt", "repos/app/stuff.md", ".dev-mgmt/workspace.yaml", ".env.local", "Secrets/init.md", "notes.md", "root\\a.md", "read.exe"} {
		_, _, e := w.readLinkFile(bad)
		wantError(t, e, "")
	}
	wrong := old
	wrong.From = "bad"
	wrong.To = "foo"
	_, e := w.checkLink(wrong, wrong.File, []move{{"bad", "foo"}})
	wantError(t, e, "不存在")
	wrong.From = "Secrets/f"
	_, e = w.checkLink(wrong, wrong.File, nil)
	wantError(t, e, "")
	for _, m := range []struct {
		body  string
		items []pathUpdate
	}{
		{"[issues/note.md.bak]", []pathUpdate{old}}, {"none", []pathUpdate{old}},
		{"one", []pathUpdate{{From: "x", To: "$HOME", Count: 1}}},
		{"issues/note.md issues/note.md", []pathUpdate{old, old}},
	} {
		_, e := replaceLinks([]byte(m.body), m.items)
		wantError(t, e, "")
	}
	a := initArgs{Mode: organizeMode, Moves: in["moves"].([]move), PathUpdates: in["path_updates"].([]pathUpdate)}
	p, e := w.reviewInit(a)
	must(t, e)
	j := journal{Moves: map[string]string{}, Updates: map[string]string{}}
	wantError(t, w.applyUpdates(a.PathUpdates, p, &j), "未找到")
	for _, m := range a.Moves {
		must(t, w.moveOne(m, &j))
	}
	v := rejectRecord(t, w, journalFile, 1)
	wantError(t, v.applyUpdates(a.PathUpdates, p, &j), errInterrupted.Error())
	write(t, s.file("AGENTS.md"), "manual changes")
	wantError(t, w.applyUpdates(a.PathUpdates, p, &j), "STALE_PLAN")
	must(t, os.Remove(s.file("AGENTS.md")))
	wantError(t, w.applyUpdates(a.PathUpdates, p, &j), "不存在")
}

func TestReferenceAfterRootMigration(t *testing.T) {
	s, a := rootLab(t)
	write(t, s.file(".agent/runtime.yml"), "entry: ../src/code.txt\n")
	write(t, s.file(".agent/config.json"), "\ufeff{\"source\":\"src/code.txt\"}\n")
	update := Object{"mode": organizeMode, "path_updates": []pathUpdate{
		{File: ".agent/runtime.yml", From: "../src/code.txt", To: "../repos/web/src/code.txt", Count: 1},
		{File: ".agent/config.json", From: "src/code.txt", To: "repos/web/src/code.txt", Count: 1, WorkspaceRelative: true},
	}}
	s.ok("lead", "init apply", s.answered(a, Object{"root:web": "relocate", "branch:web": "defer"}))
	p := s.answered(update, Object{"paths:update": "update"})
	write(t, s.file("src/code.txt"), "new workspace file")
	s.fail("lead", "init apply", p)
	if content(t, s.file(".agent/runtime.yml")) != "entry: ../src/code.txt\n" || content(t, s.file("src/code.txt")) != "new workspace file" {
		t.Fatal("rewrote a reused path")
	}
	must(t, renameNew(s.file("src"), s.file("keep-new")))
	s.ok("lead", "init apply", s.answered(update, Object{"paths:update": "update"}))
	s.ok("lead", "init apply", s.answered(update, nil))
	if content(t, s.file(".agent/runtime.yml")) != "entry: ../repos/web/src/code.txt\n" ||
		content(t, s.file(".agent/config.json")) != "\ufeff{\"source\":\"repos/web/src/code.txt\"}\n" ||
		content(t, s.file("repos/web/src/code.txt")) != "base\n" || content(t, s.file("keep-new/code.txt")) != "new workspace file" {
		t.Fatal("invalid recovery of known paths")
	}
	w := s.workspace("lead")
	ch, e := w.rootChange()
	must(t, e)
	var j journal
	must(t, w.read(journalFile, &j))
	c, e := w.catalog()
	must(t, e)
	ch.Layout.Entries = append(ch.Layout.Entries, "../outside")
	_, e = w.relocatedPaths(ch, j, c)
	wantError(t, e, "迁移映射")
}

func TestReferenceConfigurationSafety(t *testing.T) {
	s := lab(t)
	write(t, s.file("notes/old.md"), "doc")
	write(t, s.file("settings.json"), `{"path":"notes/old.md"}`)
	item := pathUpdate{File: "settings.json", From: "notes/old.md", To: `docs\ui\help.md`, Count: 1}
	a := initArgs{Mode: organizeMode, Moves: []move{{"notes/old.md", "docs/ui/help.md"}}, PathUpdates: []pathUpdate{item}}
	w := s.workspace("lead")
	_, e := w.reviewInit(a)
	wantError(t, e, "语法")
	if exists(s.file("docs/ui/help.md")) || content(t, s.file("settings.json")) != `{"path":"notes/old.md"}` {
		t.Fatal("modified invalid configuration")
	}
	a.PathUpdates[0].To = "docs/ui/help.md"
	p, e := w.reviewInit(a)
	must(t, e)
	j := journal{Moves: map[string]string{}, Updates: map[string]string{}}
	must(t, w.moveOne(a.Moves[0], &j))
	write(t, s.file("notes/old.md"), "new")
	wantError(t, w.applyUpdates(a.PathUpdates, p, &j), "重新占用")
	if validLinkConfig("file.YAML", []byte("key: ok\n---\nbad: [")) || !validLinkConfig("config.yml", []byte("key: ok\n---\nx: fine")) {
		t.Fatal("YAML document validation failed")
	}
	if moveTarget("docs/Secrets/record.md") {
		t.Fatal("unprotected secret target")
	}
	_, e = replaceLinks([]byte("never"), []pathUpdate{{From: "", To: "target", Count: 1}})
	wantError(t, e, "字面路径")
}

func TestReferenceConcurrentEdit(t *testing.T) {
	s, in := linkFixture(t)
	w := s.workspace("lead")
	a := initArgs{Mode: organizeMode, Moves: in["moves"].([]move), PathUpdates: in["path_updates"].([]pathUpdate)}
	p, err := w.reviewInit(a)
	must(t, err)
	j := journal{Moves: map[string]string{}, Updates: map[string]string{}}
	for _, m := range a.Moves {
		must(t, w.moveOne(m, &j))
	}
	v := *w
	v.saveRecord = func(path string, value any) error {
		write(t, s.file("AGENTS.md"), "new team rule\n")
		return w.saveRecord(path, value)
	}
	wantError(t, v.applyUpdates(a.PathUpdates, p, &j), "STALE_PLAN")
	if content(t, s.file("AGENTS.md")) != "new team rule\n" {
		t.Fatal("overwrote edit made while flushing the journal")
	}
}

func TestReferenceRecovery(t *testing.T) {
	s, in := linkFixture(t)
	args := s.answered(in, Object{"paths:update": "update"})
	s.interrupt("lead", "init apply", args, journalFile, 7)
	if !strings.Contains(content(t, s.file("AGENTS.md")), ".dev-mgmt") || !strings.Contains(content(t, s.file("README.md")), "issues/note.md") {
		t.Fatal("expected partial edits")
	}
	s.ok("lead", "init apply", s.answered(in, Object{"paths:update": "update"}))
	if !strings.Contains(content(t, s.file("README.md")), "docs/research/new/note.md") {
		t.Fatal("incomplete recovery")
	}
}
