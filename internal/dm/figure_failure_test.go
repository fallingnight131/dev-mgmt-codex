package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFigureInterruptedCopyAndReceipt(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	input := figureInput{ID: "flow", Title: "流程", Source: "demo", Files: []string{"file.svg", "file.mmd"}, Reviewed: true}
	write(t, s.file("file.svg"), "original")
	write(t, s.file("file.mmd"), sampleFlow)
	f := figure{ID: input.ID, Title: input.Title}
	x := artifact{ID: f.fileID(1), Kind: "figures", Dir: f.dir(1)}
	files, _, e := w.figureInputs(input, "")
	must(t, e)
	for _, b := range files {
		b.Path = x.Dir + "/" + b.Path
		x.Files = append(x.Files, b)
	}
	marker, _, e := w.figureClaim(x)
	must(t, e)
	src := s.file(x.Dir)
	_, e = saveFigure(rejectRecord(t, w, artifactFile, 1), input)
	wantError(t, e, errInterrupted.Error())
	if exists(src) || exists(marker) || content(t, s.file("file.svg")) != "original" {
		t.Fatal("rollback leaked files")
	}
	write(t, filepath.Join(src, "file.svg"), "original")
	_, e = saveFigure(w, input)
	wantError(t, e, "已占用")
	must(t, w.startFigureCopy(x))
	other := x
	other.ID = "other"
	wantError(t, w.startFigureCopy(other), "复制记录")
	write(t, filepath.Join(src, "unexpected"), "untracked")
	_, e = saveFigure(w, input)
	wantError(t, e, "未登记")
	must(t, os.Remove(filepath.Join(src, "unexpected")))
	write(t, filepath.Join(src, "file.svg"), "changed")
	_, e = saveFigure(w, input)
	wantError(t, e, "发生变化")
	write(t, filepath.Join(src, "file.svg"), "original")
	_, e = saveFigure(rejectRecord(t, w, artifactFile, 1), input)
	wantError(t, e, errInterrupted.Error())
	if !exists(marker) || content(t, filepath.Join(src, "file.mmd")) != sampleFlow {
		t.Fatal("retry lost pending files")
	}
	result, e := saveFigure(w, input)
	must(t, e)
	if exists(marker) || result.(Object)["version"] != 1 {
		t.Fatal("retry failed")
	}
	_, e = saveFigure(w, input)
	must(t, e)
	x, e = w.asset(x.ID)
	must(t, e)
	if len(x.Files) != 2 {
		t.Fatal("retry changed manifest")
	}
}

func TestFigureInputBoundsAndPermissions(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	src := "test.svg"
	write(t, s.file(src), "one")
	good := chartInput("valid", 0, src)
	for _, sub := range []string{"save", "find", "compare", "show", "maintain", "inbox"} {
		var args Object
		if sub == "save" {
			args = good
		}
		s.fail("intruder", "figure "+sub, args)
	}
	for k, v := range (Object{"id": "fig-art-reserved", "title": "../x", "task": "absent", "created_at": "?", "based_on": 3, "origin": "fake", "turn": "?", "link": true, "reviewed": false, "revision": 2, "artifact": "no", "source": sampleAssignment + "longlonglong"}) {
		s.fail("lead", "figure save", mapsWith(good, k, v))
	}
	s.fail("ops", "figure save", mapsWith(good, "session", "previous"))
	s.fail("lead", "figure save", mapsWith(good, "origin", "missing"))
	write(t, s.file("secret.svg"), sampleAssignment+"longlonglong")
	write(t, s.file("script.py"), "draft")
	for _, files := range [][]string{{src, src}, {"../bad.svg"}, {".dev-mgmt/private.svg"}, {"script.py"}, {"secret.svg"}, nil} {
		s.fail("lead", "figure save", mapsWith(good, "files", files))
	}
	for _, query := range []Object{{"limit": -1}, {"since": "11-00"}, {"version": -1}} {
		s.fail("lead", "figure find", query)
	}
	s.ok("lead", "figure save", good)
	s.fail("lead", "figure save", mapsWith(good, "id", "VALID"))
	s.fail("lead", "figure save", mapsWith(good, "title", "冲突"))
	d := s.ok("lead", "figure save", mapsWith(good, "user_requested", true))
	assertField(t, d, "revision", float64(2))
	assertField(t, chartEntry(d), "user_requested", true)
	review := chartReview("valid", 1, 2, "current")
	s.fail("intruder", "figure review", review)
	for k, v := range (Object{"state": "?", "revision": 1, "confirm": false, "version": -1, "reason": " "}) {
		s.fail("lead", "figure review", mapsWith(review, k, v))
	}
	s.fail("lead", "figure review", mapsWith(review, "state", ""))
	write(t, s.file("other.svg"), "other")
	s.ok("lead", "artifact save", Object{"id": "blocked-v001", "source": "test", "kind": "reports", "scene": "检查", "reviewed": true, "files": []string{"other.svg"}})
	s.refused("lead", "figure save", chartInput("blocked", 0, "other.svg"), "占用")
	w := s.workspace("lead")
	a, e := w.figures()
	must(t, e)
	f := a.Figures["valid"]
	f.Current = 2
	wantError(t, w.publishGallery(a), "无效")
	f.Current = 1
	wantError(t, a.validateFigures(), "当前指向")
	f.Current = 0
	f.Versions[0].Asset = "unknown"
	if w.figureRow(a, f, f.Versions[0]).Availability != "missing" {
		t.Fatal("orphan accepted")
	}
	f.Versions[0].State = "archived"
	must(t, w.save(artifactFile, a))
	_, e = w.pictureHandover(session{ID: "lead", Role: "primary"})
	must(t, e)
	cfg := s.file(meta + "/workspace.yaml")
	before := content(t, cfg)
	write(t, cfg, strings.Replace(before, "keep_last: 5", "keep_last: -1", 1))
	s.fail("lead", "figure find", nil)
}

func TestFigureCorruptionStopsWrites(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	brokenRecord(t, w, memoryFile, func() error { _, _, e := w.figureBasis(nil, []string{"id"}); return e })
	brokenRecord(t, w, baselineFile, func() error { _, e := cleanupFigures(w, cleanupArgs{}); return e })
	brokenRecord(t, w, captureFile, func() error { _, e := w.pictureHandover(session{ID: "lead"}); return e })
	brokenRecord(t, w, artifactFile, func() error {
		_, e := w.pictureHandover(session{ID: "lead"})
		wantError(t, e, "配置")
		_, e = w.captureMessage(historyInput{Session: "lead", Turn: "example", Message: flowBlock})
		wantError(t, e, "配置")
		status := Object{}
		w.figureStatus(status)
		if status["figure_error"] == nil {
			t.Fatal("corrupt catalog ignored")
		}
		for _, sub := range []string{"save", "find", "compare", "show", "review", "maintain", "cleanup"} {
			var args Object
			if sub == "save" {
				args = chartInput("id", 0, "a.png")
			}
			if sub == "review" {
				args = chartReview("id", 1, 1, "draft")
			}
			s.refused("lead", "figure "+sub, args, "配置")
		}
		_, e = w.figures()
		return e
	})
	must(t, w.save(memoryFile, memoryIndex{Version: 2, Records: map[string]memory{
		"dep": {Fact: fact{ID: "dep"}, State: "active", Revision: 1, BasedOn: map[string]int{"missing": 1}},
		"ok":  {Fact: fact{ID: "ok"}, State: "active", Revision: 1},
	}}))
	_, _, e := w.figureBasis(nil, []string{"ok", "ok"})
	must(t, e)
	_, _, e = w.figureBasis(nil, []string{"dep"})
	wantError(t, e, "已修订")
}
