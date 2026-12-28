package dm

import (
	"os"
	"strings"
	"testing"
)

func TestFigureHandoverCheckpoints(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	write(t, s.file("draft.svg"), "unmodified")
	write(t, s.file("docs/req.md"), "v1")
	data := mapsWith(chartInput("process", 0, "draft.svg"), "evidence", []string{"docs/req.md"})
	saved := s.ok("lead", "figure save", data)
	path := s.file(chartFile(saved))
	s.ok("lead", "figure review", chartReview("process", 1, 1, "current"))
	w := s.workspace("ops")
	ops := session{Role: "operations", ID: "ops"}
	view, e := w.pictureHandover(ops)
	must(t, e)
	if len(view.lines) != 0 {
		t.Fatal("unrelated image reached ops")
	}
	s.ok("ops", "figure show", Object{"id": "process"})
	view, e = w.pictureHandover(ops)
	must(t, e)
	if !strings.Contains(strings.Join(view.lines, " "), "process@v001") {
		t.Fatal("shown image not in handover")
	}
	msg := mapsWith(supplement("old", flowBlock), "session", "lead")
	c := s.ok("lead", "figure collect", msg)["added"].([]any)[0].(Object)
	candidate := s.file(c["path"].(string))
	original := content(t, candidate)
	write(t, candidate, "broken")
	s.refused("lead", "rotation prepare", handoverInput("lead", true), "figure inbox")
	write(t, candidate, original)
	s.ok("lead", "figure save", captureArgs(c))
	r := s.prepareAssigned("lead", "new", true)
	note := content(t, s.file(meta+"/"+r["note"].(string)))
	for _, v := range []string{"项目图册", "process@v001", "自动选型流程", "source_only", "figure find"} {
		if !strings.Contains(note, v) {
			t.Fatalf("missing %s", v)
		}
	}
	if strings.Contains(note, sampleFlow) {
		t.Fatal("source pasted into note")
	}
	s.refused("lead", "figure review", chartReview("process", 1, 2, "archived"), "READ_ONLY")
	write(t, s.file("docs/req.md"), "v2")
	s.fail("new", "rotation accept", acceptInput(r))
	write(t, s.file("docs/req.md"), "v1")
	write(t, path, "changed")
	s.fail("new", "rotation accept", acceptInput(r))
	write(t, path, "unmodified")
	r = s.ok("new", "rotation accept", acceptInput(r))
	must(t, os.Remove(path))
	s.refused("new", "rotation archive", archiveInput(r, "plan"), "图片")
	write(t, path, "unmodified")
	r = s.ok("new", "rotation archive", archiveInput(r, "plan"))
	s.ok("new", "rotation archive", archiveInput(r, "record"))
	if chartFile(s.ok("new", "figure show", Object{"id": "process"})) != chartFile(saved) {
		t.Fatal("handoff lost original")
	}
}
func TestFigureHandoverAllowsKeepingSource(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	msg := mapsWith(supplement("old", flowBlock), "session", "lead")
	c := s.ok("lead", "figure collect", msg)["added"].([]any)[0].(Object)
	r := s.prepareAssigned("lead", "new", false)
	if !strings.Contains(content(t, s.file(meta+"/"+r["note"].(string))), "figure inbox") {
		t.Fatal("missing inbox warning")
	}
	s.ok("new", "rotation accept", acceptInput(r))
	s.ok("new", "figure save", captureArgs(c))
	s.fail("lead", "figure inbox", nil)
	assertField(t, s.ok("new", "figure inbox", nil), "count", float64(0))
}
func TestFigureTaskAndArtifactIntegration(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1001", "web")
	src := "docs/screen.png"
	write(t, s.file(src), "screenshot")
	in := mapsWith(chartInput("chart", 0, src), "task", "1001")
	in["repo"] = "web"
	s.fail("lead", "figure save", mapsWith(in, "repo", "foreign"))
	s.fail("ops", "figure save", mapsWith(in, "task", "0000"))
	r := s.ok("dev-1001", "figure save", in)
	v := chartEntry(r)
	assertField(t, v, "branch", "feat/1001")
	assertField(t, v, "commit", gitTest(t, s.tree("1001", "web"), "rev-parse", "HEAD"))
	if v["snapshot"] == nil {
		t.Fatal("snapshot missing")
	}
	a := Object{"id": "screen1", "task": "1001", "scene": "预览", "source": "实例 01", "files": []string{src}, "reviewed": true}
	x := s.ok("dev-1001", "artifact save", a)
	y := s.ok("lead", "figure find", Object{"task": "1001", "category": "acceptance"})
	assertField(t, y, "total", float64(1))
	shot := chartItems(y)[0].(Object)
	if x["files"].([]any)[0].(Object)["path"] != shot["files"].([]any)[0].(Object)["path"] {
		t.Fatal("copied acceptance screenshot")
	}
	a["id"] = "screen2"
	write(t, s.file(src), "updated")
	s.ok("ops", "artifact save", a)
	assertField(t, s.ok("ops", "figure find", Object{"id": shot["id"]}), "total", float64(2))
	alias := mapsWith(chartInput("imported", 0), "artifact", "screen1")
	s.fail("lead", "figure save", alias)
	alias["task"] = "1001"
	linked := s.ok("lead", "figure save", alias)
	assertField(t, chartEntry(linked), "artifact", "screen1")
	z := s.ok("lead", "figure cleanup", Object{"tasks": []string{"1001"}})
	if len(z["protected"].(Object)) != 4 {
		t.Fatal(z)
	}
}

func TestFigureBlocksLateHistoryArchiveAndTaskRetirement(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	user := Object{"session": "previous", "state": "verified", "original_path": "project", "last_turn": "turn", "evidence": "逐项提取", "safe_to_archive": true}
	authorizeArchive(t, w, "previous")
	s.ok("lead", "session history", user)
	c := s.ok("lead", "figure collect", supplement("turn", flowBlock))["added"].([]any)[0].(Object)
	original := s.file(c["path"].(string))
	source := content(t, original)
	write(t, original, "lost")
	user["state"], user["revision"], user["receipt"] = "archived", 1, "receipt"
	s.refused("lead", "session history", user, "图片")
	bucket := s.ok("lead", "init sessions", nil)["history"].(Object)
	if len(bucket["blocked"].([]any)) != 1 {
		t.Fatal("late import ignored")
	}
	write(t, original, source)
	s.ok("lead", "figure save", captureArgs(c))
	s.ok("lead", "session history", user)
	s.ok("lead", "task create", Object{"id": "local", "non_code": true, "title": "画图", "confirm": true})
	s.bind("writer", "local")
	item := mapsWith(supplement("late", "~~~svg\n<svg>late</svg>\n~~~"), "session", "writer")
	late := s.ok("writer", "figure collect", item)["added"].([]any)[0].(Object)
	original = s.file(late["path"].(string))
	source = content(t, original)
	write(t, original, "damaged")
	plan := s.ok("lead", "task close", Object{"id": "local"})
	if len(plan["blocked"].([]any)) == 0 {
		t.Fatal("task closed with pending pictures")
	}
	write(t, original, source)
	s.ok("writer", "figure save", captureArgs(late))
	ar := s.archiveInput(s.finishInput("local", "single", false))
	last := mapsWith(item, "message", "~~~svg\n<svg>last</svg>\n~~~")
	c = s.ok("writer", "figure collect", last)["added"].([]any)[0].(Object)
	s.refused("lead", "task archived", ar, "图片")
	s.ok("lead", "figure save", captureArgs(c))
}
