package dm

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestBriefAndSurveyConcurrency(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.fail("unknown", "status brief", nil)
	s.create("1001", "web")
	w := s.workspace("dev-1001")
	w.gitOutput = func(*exec.Cmd) ([]byte, error) { t.Fatal("brief invoked Git"); return nil, nil }
	view, e := briefStatus(w, empty{})
	must(t, e)
	if view.(Object)["task"].(Object)["worktrees"].(Object)["web"] == nil {
		t.Fatal(view)
	}
	brief := s.ok("lead", "status brief", nil)
	assertField(t, brief, "registered_only", true)
	if brief["tasks"] != nil || brief["repositories"] != nil || brief["desktop"] != nil {
		t.Fatal(brief)
	}
	must(t, w.save(usageFile, usageIndex{"dev-1001": {Turns: 1000}}))
	checked := interceptGit(t, s.workspace("lead"), 1, func(c *exec.Cmd) ([]byte, error) {
		assertField(t, s.ok("lead", "ops route", Object{"request": "启动"}), "state", "dispatch")
		s.workspace("lead").submitHook(lifecycleEvent{Event: "Stop", Turn: "survey", Reply: flowBlock})
		return c.Output()
	}, "rev-parse", "--show-toplevel")
	snapshot, e := status(checked, empty{})
	must(t, e)
	rows := snapshot.(Object)["rotation"].(Object)["sessions"].([]Object)
	if last := rows[len(rows)-1]; last["prompt"] != true || last["session"] != "dev-1001" {
		t.Fatal(last)
	}
	s.workspace("ops").checkStatusPrompts(snapshot.(Object))
	if rows[len(rows)-1]["prompt"] != false {
		t.Fatal("stale ownership")
	}
	assertField(t, s.ok("lead", "figure inbox", nil), "count", float64(1))
	assertField(t, s.ok("lead", "rotation check", nil)["usage"].(Object), "turns", float64(1))
}

func TestEventsRetainAllowedBytesAndCounts(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	t.Chdir(s.dir)
	w := s.workspace("lead")
	write(t, s.file("image.png"), "old-file")
	stop := Object{"cwd": s.dir, "session_id": "lead", "turn_id": "first", "hook_event_name": "Stop", "prompt": "do-not-copy", "last_assistant_message": "private-text\n" + flowBlock + "\n![img](image.png)\n![missing](https://example.invalid/foo.png)"}
	lock, e := w.lock("workspace")
	must(t, e)
	for range 2 {
		hookTest(t, stop)
		hookTest(t, Object{"cwd": s.dir, "session_id": "lead", "turn_id": "first", "hook_event_name": "PostCompact", "trigger": "auto"})
	}
	lock()
	files, e := w.rotationEntries(hookSpool)
	must(t, e)
	if len(files) != 4 || exists(s.file(meta+"/"+captureFile)) {
		t.Fatal("expected deferred writes")
	}
	for _, f := range files {
		raw := content(t, s.file(meta+"/"+hookSpool+"/"+f.Name()))
		for _, bad := range []string{"private-text", "do-not-copy", "example.invalid"} {
			if strings.Contains(raw, bad) {
				t.Fatal("unexpected data in hook spool")
			}
		}
	}
	write(t, s.file("image.png"), "different")
	must(t, os.WriteFile(s.file(meta+"/"+hookSpool+"/unrelated.txt"), []byte("mine"), 0600))
	if e = w.replayHooks(1); !errors.Is(e, errPendingHook) {
		t.Fatal(e)
	}
	inbox := s.ok("lead", "status brief", nil)["figures"].(Object)
	assertField(t, inbox, "inbox", float64(3))
	items, e := w.captures()
	must(t, e)
	found := false
	for _, c := range items {
		if c.Original == "image.png" {
			found = true
			if content(t, s.file(c.Path)) != "old-file" {
				t.Fatal("link reread during delivery")
			}
		}
	}
	if !found {
		t.Fatal("missing image")
	}
	files, e = w.rotationEntries(hookSpool)
	must(t, e)
	if len(files) != 1 || files[0].Name() != "unrelated.txt" {
		t.Fatal("incorrect cleanup")
	}
	u := s.ok("lead", "rotation check", nil)["usage"].(Object)
	assertField(t, u, "turns", float64(1))
	assertField(t, u, "images", float64(3))
	assertField(t, u, "compactions", float64(1))
}

func TestEventsCrashAndPolicy(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	h := hookEvent{Session: "lead", Turn: "once", Count: true, Images: 1}
	pics, e := w.preparePictures(historyInput{Session: "lead", Turn: "once", At: now()}, replyPictures(flowBlock))
	must(t, e)
	h.Pictures = pics
	must(t, w.enqueueEvent(h))
	if rejectRecord(t, w, usageFile, 1).replayHooks(0) == nil {
		t.Fatal("lost pending event")
	}
	m, e := w.captures()
	must(t, e)
	if len(m) != 1 {
		t.Fatal(m)
	}
	must(t, w.replayHooks(0))
	must(t, w.enqueueEvent(h))
	must(t, w.replayHooks(0))
	u, e := w.usage()
	must(t, e)
	if u["lead"].Turns != 1 || u["lead"].Revision != 1 {
		t.Fatal(u)
	}
	for _, field := range []string{usageFile, captureFile} {
		copy := rejectRecord(t, w, field, 1)
		copy.submitHook(lifecycleEvent{Event: "Stop", Turn: "err-" + strings.ReplaceAll(field, "/", "-"), Reply: flowBlock})
		files, e := w.rotationEntries(hookSpool)
		must(t, e)
		if len(files) != 1 {
			t.Fatal("failed delivery not retried")
		}
		must(t, w.replayHooks(0))
	}
	w.Config.Rotation.Enabled = false
	w.Config.Figures.Capture = false
	must(t, w.applyEvent(h))
	h.Session = "unknown"
	if w.applyEvent(h) == nil {
		t.Fatal("unbound replay")
	}
	w.Config.Rotation.Enabled = true
	if w.applyEvent(hookEvent{Session: "lead", Count: true, Turn: "../untrusted"}) == nil {
		t.Fatal("bad turn")
	}
}

func TestEventsDamagedSpool(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	p := s.file(meta + "/" + hookSpool)
	write(t, p, "not a directory")
	if w.replayHooks(0) == nil {
		t.Fatal("bad spool")
	}
	if s.ok("lead", "status brief", nil)["event_error"] == nil {
		t.Fatal("missing pending event warning")
	}
	if s.ok("lead", "status", nil)["event_error"] == nil {
		t.Fatal("hidden mismatch")
	}
	must(t, os.Rename(p, p+"-bad"))
	name := fmt.Sprintf("%019d-%s.json", 42, digest([]byte("bad")))
	write(t, p+"/"+name, "bad")
	if w.replayHooks(0) == nil || !exists(p+"/"+name) {
		t.Fatal("removed unverified event")
	}
	if w.replayFile("absent") == nil || w.replayFile("../parent") == nil {
		t.Fatal("invalid path")
	}
	must(t, os.Rename(p+"/"+name, p+"/ignored"))
	must(t, os.MkdirAll(p+"/"+name, 0700))
	if w.replayFile(name) == nil {
		t.Fatal("directory")
	}
	h := hookEvent{Session: "lead", Turn: "first", Count: true}
	for i := 0; i < 6; i++ {
		c := capture{ID: "cap-001", Session: h.Session, Turn: h.Turn, Kind: "mmd", State: "waiting", At: now(), SHA: digest([]byte("hello"))}
		c.Path = c.staged()
		pic := preparedPicture{c, []byte("hello")}
		switch i {
		case 0:
			pic.Item.Path = "../escape"
		case 1:
			pic.Item.Original = "secrets/secret.png"
		case 2:
			pic.Item.Note = "redacted"
		case 3:
			pic.Item.ID = "../escape"
		case 4:
			h.Compact = true
		case 5:
			h.Compact = false
			pic.Data = []byte("new")
		}
		h.Pictures = []preparedPicture{pic}
		if validEvent(h) {
			t.Fatal("unsafe event", i)
		}
	}
	w.submitHook(lifecycleEvent{Event: "Stop", Turn: "still-counted"})
	u, e := w.usage()
	must(t, e)
	if u["lead"].Turns != 1 {
		t.Fatal("a bad prior event blocked new usage")
	}
}

func TestEventsAutomaticReplayAndLimits(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	var msg strings.Builder
	for i := range 66 {
		fmt.Fprintf(&msg, "![image](p-%d.png)\n", i)
	}
	unlock, e := w.lock("workspace")
	must(t, e)
	for i := range 10 {
		w.submitHook(lifecycleEvent{Event: "Stop", Turn: fmt.Sprintf("t%d", i)})
	}
	unlock()
	w.submitHook(lifecycleEvent{Event: "Stop", Turn: "last", Reply: msg.String()})
	files, e := w.rotationEntries(hookSpool)
	must(t, e)
	if len(files) != 3 {
		t.Fatal("did not respect automatic replay cap", len(files))
	}
	hint := w.lifecycle(lifecycleEvent{Session: "lead", Turn: "next", Event: "UserPromptSubmit"})
	if !strings.Contains(hint, "figure inbox") {
		t.Fatal(hint)
	}
	m, e := w.captures()
	must(t, e)
	u, e := w.usage()
	must(t, e)
	if len(m) != 65 || u["lead"].Images != 66 || u["lead"].Last != "last" || u["lead"].Turns != 11 {
		t.Fatal(len(m), u["lead"])
	}
	for _, v := range m {
		v.Original = "../x.png"
		if validEvent(hookEvent{Turn: v.Turn, Session: v.Session, Pictures: []preparedPicture{{Item: v}}}) {
			t.Fatal("unsafe path")
		}
		break
	}
	must(t, w.enqueueEvent(hookEvent{Session: "unbound", Turn: "unbound", Count: true}))
	if hint = w.lifecycle(lifecycleEvent{Session: "lead", Event: "UserPromptSubmit"}); !strings.Contains(hint, "未合并") {
		t.Fatal(hint)
	}
	if s.ok("lead", "figure inbox", nil)["event_error"] == nil {
		t.Fatal("unclear event state")
	}
	s.fail("lead", "rotation prepare", nil)
}
