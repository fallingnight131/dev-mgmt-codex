package dm

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleFlow = "flowchart LR\n  A-->B\n"
const flowBlock = "```mermaid\n" + sampleFlow + "```\n"

func supplement(turn, text string) Object {
	return Object{"confirm": true, "session": "previous", "turn": turn, "created_at": "2025-09-30T13:52:00+08:00", "message": text}
}
func captureArgs(c Object) Object {
	return Object{"capture": c["id"], "title": "历史图片", "source": "原会话", "reviewed": true}
}
func discardArgs(id string) Object {
	return Object{"confirm": true, "id": id, "reason": "无关的链接"}
}

func TestFigureHookProtectsEphemeralFiles(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	t.Chdir(s.dir)
	path := "worktrees/tasks/1001/web/图 1.png"
	img := string([]byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 255})
	write(t, s.file(path), img)
	msg := "private words\n" + flowBlock + "![图](<" + filepath.ToSlash(s.file(path)) + ">)\n~~~svg\n<svg>demo</svg>\n~~~\n"
	event := Object{"cwd": s.dir, "session_id": "lead", "turn_id": "turn1", "hook_event_name": "Stop", "last_assistant_message": msg}
	for range 2 {
		if hookTest(t, event) != "" {
			t.Fatal("Stop interrupted the conversation")
		}
	}
	must(t, os.Remove(s.file(path)))
	prompt := Object{"cwd": s.dir, "session_id": "lead", "turn_id": "turn2", "hook_event_name": "UserPromptSubmit", "prompt": "继续"}
	if !strings.Contains(hookTest(t, prompt), "figure inbox") || !strings.Contains(hookTest(t, mapsWith(prompt, "prompt", "上次那张图")), "figure find") {
		t.Fatal("missing handoff hint")
	}
	if h := hookTest(t, mapsWith(prompt, "prompt", "把按钮改成蓝色")); h != "" {
		t.Fatal("unrelated task scanned picture queue", h)
	}
	list := s.ok("lead", "figure inbox", nil)
	assertField(t, list, "count", float64(3))
	assertField(t, s.ok("ops", "figure inbox", nil), "count", float64(0))
	if strings.Contains(content(t, s.file(meta+"/"+captureFile)), "private words") {
		t.Fatal("reply stored")
	}
	for _, raw := range chartItems(list) {
		c := raw.(Object)
		tmp := s.file(c["path"].(string))
		if !strings.HasPrefix(c["path"].(string), meta+"/local/figure-inbox/") {
			t.Fatal("unexpected staging")
		}
		expected := map[string]string{"svg": "<svg>demo</svg>\n", "mmd": sampleFlow, "link": img}[c["kind"].(string)]
		if content(t, tmp) != expected {
			t.Fatal("staged bytes changed")
		}
		args := mapsWith(captureArgs(c), "id", "test-"+c["kind"].(string))
		s.fail("ops", "figure save", args)
		saved := s.ok("lead", "figure save", args)
		if content(t, s.file(chartFile(saved))) != expected || exists(tmp) {
			t.Fatal("lost original or kept temporary copy")
		}
		assertField(t, chartEntry(saved), "session", "lead")
		s.fail("lead", "figure save", args)
	}
	if hookTest(t, prompt) != "" {
		t.Fatal("stale hint")
	}
	write(t, s.file(path), img)
	hookTest(t, mapsWith(event, "turn_id", "turn3"))
	assertField(t, s.ok("lead", "figure inbox", nil), "count", float64(0))
	cfg := s.file(meta + "/workspace.yaml")
	write(t, cfg, strings.Replace(content(t, cfg), "capture_inline: true", "capture_inline: false", 1))
	hookTest(t, mapsWith(event, "last_assistant_message", "~~~xml\n<svg>disabled</svg>\n~~~\n"))
	assertField(t, s.ok("lead", "status", nil)["figures"].(Object), "capture_inline", false)
	assertField(t, s.ok("lead", "figure inbox", nil), "count", float64(0))
}
func TestFigureHistoryPrivacyAndGaps(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	var buf bytes.Buffer
	if Main([]string{"figure", "collect", "--json", "{}"}, strings.NewReader(""), &buf) == 0 || !strings.Contains(buf.String(), "--input -") {
		t.Fatal(buf.String())
	}
	data := supplement("old-1", "```dummy\n![skip](a.svg)\n```\n")
	for key, v := range (Object{"confirm": false, "turn": "../no", "message": "", "created_at": "?"}) {
		s.fail("lead", "figure collect", mapsWith(data, key, v))
	}
	s.fail("ops", "figure collect", data)
	s.fail("unbound", "figure collect", supplement("x", flowBlock))
	assertField(t, s.ok("lead", "figure collect", data), "count", float64(0))
	assertField(t, s.ok("lead", "figure collect", supplement("other", "normal text")), "count", float64(0))
	delete(data, "created_at")
	data["message"] = "~~~mermaid\n" + sampleAssignment + "verylongtestvalue\n~~~\n![ref](https://example.invalid/hidden.png)\n![danger](.dev-mgmt/local/a.png)\n![unknown](docs/absent.png)\n"
	ss := s.ok("lead", "figure collect", data)
	assertField(t, ss, "count", float64(4))
	assertField(t, s.ok("lead", "figure collect", data), "count", float64(0))
	inbox := content(t, s.file(meta+"/"+captureFile))
	for _, x := range []string{"verylongtestvalue", "example.invalid", "local/a.png"} {
		if strings.Contains(inbox, x) {
			t.Fatal("sensitive or external link persisted")
		}
	}
	for i, v := range ss["added"].([]any) {
		c := v.(Object)
		args := captureArgs(c)
		s.fail("lead", "figure save", args)
		if i == 0 {
			args["origin"] = "missing"
			args["description"] = "原会话仅剩对话摘要"
			r := s.ok("lead", "figure save", args)
			assertField(t, r["entry"].(Object), "availability", "missing")
			assertField(t, chartEntry(r), "state", "pending")
			s.refused("lead", "figure show", Object{"id": r["id"], "version": 1}, "原件不可用")
			continue
		}
		if i == 1 {
			write(t, s.file("recovered.jpg"), "recovered")
			args["files"] = []string{"recovered.jpg"}
			s.ok("lead", "figure save", args)
			continue
		}
		discard := discardArgs(c["id"].(string))
		s.fail("ops", "figure dismiss", discard)
		s.fail("lead", "figure dismiss", mapsWith(discard, "confirm", false))
		s.ok("lead", "figure dismiss", discard)
		s.fail("lead", "figure dismiss", discard)
	}
	assertField(t, s.ok("lead", "figure inbox", nil), "count", float64(0))
	old := supplement("old-2", flowBlock+"~~~\n\n~~~\n~~~xml\n<svg/>\n~~~\n")
	a := s.ok("lead", "figure collect", old)["added"].([]any)
	c := a[0].(Object)
	p := s.file(c["path"].(string))
	write(t, p, "unexpected")
	s.refused("lead", "figure save", captureArgs(c), "变化")
	write(t, p, sampleFlow)
	r := s.ok("lead", "figure save", captureArgs(c))
	assertField(t, chartEntry(r), "created_at", "2025-09-30T05:52:00Z")
	assertField(t, chartEntry(r), "origin", "source_only")
	assertField(t, chartEntry(r), "session", "previous")
	assertField(t, chartEntry(r), "turn", "old-2")
	s.ok("lead", "figure dismiss", discardArgs(a[1].(Object)["id"].(string)))
	assertField(t, s.ok("lead", "figure collect", old), "count", float64(0))
	w := s.workspace("lead")
	for _, test := range []string{"bad%zz.png", "../out.png", "//example.invalid/im.svg", "hidden/.git/abc.svg", "docs//a.png", s.file("../out.png"), "docs/x.js"} {
		if v := w.capturePath(test); v != "" {
			t.Errorf("accepted %q", v)
		}
	}
	write(t, s.file("docs/map.mmd"), "flowchart LR\n")
	m := s.ok("lead", "figure collect", supplement("old-3", "![x](docs/map.mmd)"))["added"].([]any)
	s.ok("lead", "figure save", captureArgs(m[0].(Object)))
}

func TestFigureInboxIntegrityAndLimits(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	event := historyInput{Session: "lead", Turn: "event", At: now(), Message: flowBlock}
	c := capture{ID: "cap-fake", Session: "lead", Turn: "event", Kind: "svg", State: "waiting", SHA: "123", Path: "elsewhere"}
	must(t, w.save(captureFile, captures{c.ID: c}))
	_, err := w.captureSource(&figureInput{Capture: c.ID})
	wantError(t, err, "路径")
	c.Kind = "link"
	c.SHA = ""
	c.Path = "../external.svg"
	must(t, w.save(captureFile, captures{c.ID: c}))
	_, err = w.captureSource(&figureInput{Capture: c.ID})
	wantError(t, err, "范围")
	must(t, w.save(captureFile, captures{"other": c}))
	s.fail("lead", "figure inbox", nil)
	_, err = w.captureMessage(event)
	wantError(t, err, "损坏")
	err = w.finishCapture("bad", "saved", "")
	wantError(t, err, "损坏")
	assertField(t, s.ok("lead", "status", nil), "figure_error", "图册收件记录损坏")
	must(t, w.save(captureFile, captures{}))
	rows, err := w.captureMessage(event)
	must(t, err)
	c = rows[0]
	write(t, s.file(c.Path), "different")
	must(t, w.save(captureFile, captures{}))
	_, err = w.captureMessage(event)
	wantError(t, err, "已变化")
	write(t, s.file(c.Path), sampleFlow)
	rows, err = w.captureMessage(event)
	must(t, err)
	if len(rows) != 1 {
		t.Fatal("cannot resume")
	}
	bad := rejectRecord(t, w, captureFile, 1)
	in := figureInput{ID: "retry", Title: "恢复", Source: "test", Reviewed: true, Capture: c.ID}
	saved, err := saveFigure(bad, in)
	must(t, err)
	if saved.(Object)["inbox_warning"] == nil || !exists(s.file(c.Path)) {
		t.Fatal("receipt lost")
	}
	again, err := saveFigure(w, in)
	must(t, err)
	assertField(t, again.(Object), "duplicate", true)
	if exists(s.file(c.Path)) {
		t.Fatal("duplicate staging leaked")
	}
	event.Turn = "huge"
	event.Message = "~~~svg\n<svg>" + strings.Repeat("x", 513<<10) + "</svg>\n~~~"
	rows, err = w.captureMessage(event)
	must(t, err)
	if len(rows) != 1 || rows[0].Path != "" {
		t.Fatal("oversize image copied")
	}
	event.Message = ""
	for i := 0; i < 65; i++ {
		event.Message += "![x](docs/" + strings.Repeat("x", i+1) + ".png)\n"
	}
	_, err = w.captureMessage(event)
	wantError(t, err, "64")
}

func TestFigureTaskRelativePathsAndRenderProvenance(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	wd := s.file("worktrees/tasks/001/model")
	write(t, filepath.Join(wd, "图 (B).png"), "png bytes")
	write(t, s.file("docs/src.mmd"), sampleFlow)
	w := s.workspace("lead")
	if w.resolvePicture("./docs/src.mmd", wd) != "docs/src.mmd" || w.capturePath("Secrets/image.jpg") != "" {
		t.Fatal("invalid fallback")
	}
	event := historyInput{Session: "lead", Turn: "turn02", At: now(), cwd: wd, Message: "![效果](./图 (B).png)\n![稿](<./docs/src.mmd>)"}
	rows, e := w.captureMessage(event)
	must(t, e)
	if len(rows) != 2 || rows[0].Original != "worktrees/tasks/001/model/图 (B).png" || rows[1].Original != "docs/src.mmd" {
		t.Fatal(rows)
	}
	must(t, os.Remove(s.file("docs/src.mmd")))
	args := captureArgs(Object{"id": rows[1].ID})
	args["origin"] = "reconstructed"
	s.fail("lead", "figure save", args)
	args["files"] = []string{rows[0].Original}
	args["source_type"] = "bad/input"
	s.fail("lead", "figure save", args)
	delete(args, "source_type")
	r := s.ok("lead", "figure save", args)
	assertField(t, chartEntry(r), "source_type", "mermaid")
	assertField(t, chartEntry(r), "origin", "reconstructed")
	assertField(t, s.ok("lead", "figure find", Object{"session": "lead", "shown": true}), "total", float64(1))
	s.fail("unbound", "figure dismiss", discardArgs(rows[0].ID))
	a := Object{"source": "report", "scene": "模块", "kind": "reports", "files": []string{"analysis.mmd"}, "reviewed": true}
	write(t, s.file("analysis.mmd"), sampleFlow)
	s.ok("ops", "artifact save", a)
	rr := chartItems(s.ok("ops", "figure find", Object{"category": "reports"}))
	assertField(t, rr[0].(Object)["entry"].(Object), "origin", "source_only")
	for _, bad := range []string{"null", "improper: ["} {
		write(t, s.file(meta+"/"+captureFile), bad)
		if e := w.pictureClear(session{ID: "lead"}); e == nil {
			t.Fatal("broken inbox permitted archive")
		}
	}
}
