package dm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func layoutEntry(t *testing.T, report Object, path string) Object {
	t.Helper()
	for _, v := range report["layout_review"].([]any) {
		item := v.(Object)
		if item["path"] == path {
			return item
		}
	}
	t.Fatalf("missing layout entry %s", path)
	return nil
}

func TestLayoutClassification(t *testing.T) {
	s := lab(t)
	for _, file := range []string{"exports/demo.zip", "exports/info.txt", "exports/local/compose.yml", "exports/local/.env", "exports/tools/check.md", "backup/local.env", "snapshots/db.bin", "original-backup-01.tar", "README-local-backup.md", "mock/.env", "mock/compose.yaml", "launch.ps1", "report.pdf", "local.log", "local.db", "old.tmp", "compose.yaml", "archives/raw", "worktrees/old/a", "Secrets/private.txt", "manual/something", "stray"} {
		write(t, s.file(file), "do-not-copy-data")
	}
	s.repo("temp", "main")
	must(t, os.Rename(s.file("repos/temp"), s.file("application")))
	p := s.ok("lead", "init plan", nil)
	for path, kind := range map[string]string{"exports": "mixed", "backup": "backup", "snapshots": "snapshot", "original-backup-01.tar": "backup", "README-local-backup.md": "document", "mock": "runtime", "launch.ps1": "script", "report.pdf": "export", "local.log": "protected", "local.db": "data", "old.tmp": "temporary", "compose.yaml": "runtime", "archives": "manual", "worktrees/old": "worktree", "Secrets": "protected", "manual": "review", "application": "repository"} {
		if item := layoutEntry(t, p, path); item["kind"] != kind {
			t.Fatalf("%s = %v", path, item)
		}
	}
	parts := layoutEntry(t, p, "exports")["parts"].([]any)
	if len(parts) != 4 || parts[0].(Object)["suggested"] != "artifacts/exports/demo.zip" || parts[2].(Object)["suggested"] != localRuntime+"local" {
		t.Fatal(parts)
	}
	raw, err := json.Marshal(p)
	must(t, err)
	if strings.Contains(string(raw), "do-not-copy-data") || strings.Contains(string(raw), "private.txt") || exists(s.file(meta)) {
		t.Fatal("inventory leaked content or wrote files")
	}
	for _, m := range []move{{"exports", "artifacts/all"}, {"backup", "artifacts/deliverables/db"}, {"mock", "docs/mock"}, {"snapshots", "repos/snapshots"}, {"application", localRuntime + "app"}, {"Secrets", "docs/plain"}, {"stray", localBackups + "../bad"}, {"stray", localSnapshots + ".env"}} {
		s.fail("lead", "init plan", Object{"mode": "organize", "moves": []move{m}})
	}
	write(t, s.file("backup/old/local/compose.yaml"), "services: {}")
	s.refused("lead", "init plan", Object{"mode": "organize", "moves": []move{{"backup", localBackups + "old"}}}, "INIT_RUNTIME_REQUIRED")
}

func TestLayoutLegacyReorganization(t *testing.T) {
	s := lab(t)
	s.setup(Object{})
	w := s.workspace("lead")
	write(t, s.file("exports/demo.zip"), "example")
	write(t, s.file("exports/local/compose.yml"), "services: {}")
	write(t, s.file("README.md"), "[demo](exports/demo.zip)\n")
	var j journal
	must(t, w.read(journalFile, &j))
	j.Retained = map[string]string{"exports": "legacy reason"}
	j.Handoffs = map[string]string{"existing": "adopt"}
	j.Dirty = []string{"existing"}
	j.State = "pending_takeover"
	must(t, w.save(journalFile, j))
	paths := []string{meta + "/" + sessionsFile, meta + "/workspace.yaml", meta + "/repositories.yaml", meta + "/services.yaml", meta + "/operations/profiles/local.yaml", "AGENTS.md"}
	old := map[string]string{}
	for _, name := range paths {
		old[name] = content(t, s.file(name))
	}
	original := content(t, s.file(meta+"/"+journalFile))
	req := Object{"reorganize": true, "retain": map[string]string{"exports": "keep local compose"}, "moves": []move{{"exports/demo.zip", "artifacts/exports/demo.zip"}}}
	plan := s.ok("lead", "init plan", req)
	if layoutEntry(t, plan, "exports")["state"] != "review_retention" || plan["session_questions"] != nil || plan["mode_question"] != nil || original != content(t, s.file(meta+"/"+journalFile)) {
		t.Fatal(plan)
	}
	suggestions := plan["layout_plan"].(Object)["suggested_path_updates"].([]any)
	if len(suggestions) != 1 || suggestions[0].(Object)["to"] != "artifacts/exports/demo.zip" {
		t.Fatal(suggestions)
	}
	s.refused("lead", "init apply", s.answered(req, nil), "INIT_LAYOUT_BLOCKED")
	req["path_updates"] = suggestions
	s.refused("lead", "init apply", s.answered(req, Object{"paths:update": "update"}), "layout:retain:")
	args := s.answered(req, Object{"paths:update": "update", "layout:retain:exports": "retain"})
	write(t, s.file("exports/new.zip"), "added after confirmation")
	s.refused("lead", "init apply", args, "STALE_PLAN")
	must(t, os.Remove(s.file("exports/new.zip")))
	out := s.ok("lead", "init apply", args)
	if out["state"] != "pending_takeover" || layoutEntry(t, out, "exports")["state"] != "retained" || content(t, s.file("README.md")) != "[demo](artifacts/exports/demo.zip)\n" || content(t, s.file("artifacts/exports/demo.zip")) != "example" {
		t.Fatal(out)
	}
	var after journal
	must(t, w.read(journalFile, &after))
	if after.Handoffs["existing"] != "adopt" || !slices.Equal(j.Dirty, after.Dirty) || after.Reviewed["exports"].RecordedBy != "lead" || after.Reviewed["exports"].At == "" {
		t.Fatal(after)
	}
	for name, before := range old {
		if content(t, s.file(name)) != before {
			t.Fatal("unrelated file changed", name)
		}
	}
	s.ok("lead", "init apply", s.answered(req, nil))
	write(t, s.file("exports/new.zip"), "later")
	if layoutEntry(t, s.ok("lead", "status", nil), "exports")["state"] != "review_retention" {
		t.Fatal("exception swallowed unrelated output")
	}
}

func TestLayoutLocalBackups(t *testing.T) {
	s := lab(t)
	write(t, s.file("backup/.env"), "private data")
	write(t, s.file("backup/old.sql"), "historical")
	write(t, s.file("system-backup-2026.tar"), "tar")
	write(t, s.file("README-local-backup.md"), "backup/ system-backup-2026.tar\n")
	write(t, s.file("docs/recover.md"), "../backup/old.sql\n")
	in := Object{"mode": "organize", "moves": []move{{"backup", localBackups + "backup"}, {"system-backup-2026.tar", localBackups + "system-backup-2026.tar"}, {"README-local-backup.md", localBackups + "README-local-backup.md"}}}
	ideas := s.ok("lead", "init plan", in)["layout_plan"].(Object)["suggested_path_updates"].([]any)
	if len(ideas) != 1 || ideas[0].(Object)["file"] != "docs/recover.md" {
		t.Fatal(ideas)
	}
	in["path_updates"] = ideas
	s.fail("lead", "init apply", s.answered(in, Object{"layout:local": "replan", "paths:update": "update"}))
	if exists(s.file(meta)) {
		t.Fatal("unconfirmed data move")
	}
	s.ok("lead", "init apply", s.answered(in, Object{"layout:local": "move", "paths:update": "update"}))
	if content(t, s.file(localBackups+"backup/.env")) != "private data" || content(t, s.file(localBackups+"README-local-backup.md")) != "backup/ system-backup-2026.tar\n" || content(t, s.file("docs/recover.md")) != "../"+localBackups+"backup/old.sql\n" {
		t.Fatal("backup or index changed")
	}
	if strings.Contains(content(t, s.file(meta+"/"+journalFile)), "private data") {
		t.Fatal("persisted credentials")
	}
}

func TestLayoutReorganizationBoundary(t *testing.T) {
	s := lab(t)
	a := Object{"reorganize": true}
	s.fail("lead", "init plan", a)
	s.ok("lead", "init apply", s.answered(Object{"mode": "in_place"}, nil))
	s.fail("lead", "init apply", s.answered(a, nil))
	s.fail("other", "init plan", a)
	s.fail("lead", "init plan", mapsWith(a, "operations_session", "other"))
	write(t, s.file("unfiled.md"), "old")
	a["moves"] = []move{{"unfiled.md", "docs/design/note.md"}}
	result := s.ok("lead", "init apply", s.answered(a, nil))
	if result["mode"] != "in_place" || exists(s.file("AGENTS.md")) || exists(s.file("docs/README.md")) || !exists(s.file("docs/design/note.md")) {
		t.Fatal(result)
	}
	s.repo("test", "main")
	must(t, os.Rename(s.file("repos/test"), s.file("example")))
	s.fail("lead", "init plan", mapsWith(a, "moves", []move{{"example", "repos/new"}}))
	c := catalog{Repos: map[string]repository{"one": {Path: "app"}}, References: map[string]reference{"ref": {Path: s.file("outside/refs")}}}
	w := s.workspace("lead")
	must(t, w.save("repositories.yaml", c))
	write(t, s.file("app/notes"), "old")
	s.fail("lead", "init plan", mapsWith(a, "moves", []move{{"app/notes", "docs/note.md"}}))
	if !w.touchesCatalog(move{"outside", "docs/sample"}, c) || w.touchesCatalog(move{"apple", "docs/app"}, c) ||
		w.touchesCatalog(move{"external", "docs/file"}, catalog{References: map[string]reference{"ext": {Path: filepath.Join(t.TempDir(), "external")}, "other": {}}}) {
		t.Fatal("incorrect catalog scope")
	}
	err := conventionIndex{Extra: []string{"backup/guide.md"}}.checkLocalGuides([]move{{"backup", localBackups + "old"}})
	wantError(t, err, "规范")
}
