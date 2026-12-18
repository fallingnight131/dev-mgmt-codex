package dm

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func hookTest(t *testing.T, in Object) string {
	t.Helper()
	data, e := json.Marshal(in)
	must(t, e)
	var buf bytes.Buffer
	if Main([]string{"hook"}, bytes.NewReader(data), &buf) != 0 {
		t.Fatal(buf.String())
	}
	var out struct {
		Hook *struct {
			Event string `json:"hookEventName"`
			Hint  string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	must(t, decode(buf.Bytes(), &out))
	if out.Hook == nil {
		return ""
	}
	if out.Hook.Event != "UserPromptSubmit" || in["hook_event_name"] != out.Hook.Event {
		t.Fatal(buf.String())
	}
	return out.Hook.Hint
}
func TestRotationHooks(t *testing.T) {
	s := lab(t)
	sub := s.file("nested path/子目录")
	must(t, os.MkdirAll(sub, 0700))
	t.Chdir(sub)
	cwd, e := os.Getwd()
	must(t, e)
	input := Object{"hook_event_name": "UserPromptSubmit", "cwd": cwd, "session_id": "lead", "turn_id": "newer", "prompt": "启动自建数据库版 pwd-SENSITIVE", "transcript_path": "private-log", "last_assistant_message": "private-reply"}
	if hookTest(t, input) != "" || exists(s.file(meta)) {
		t.Fatal("uninitialized workspace touched")
	}
	setupRepos(s)
	if len(hookOutput(strings.NewReader("["))) != 0 {
		t.Fatal("malformed hook")
	}
	if h := hookTest(t, input); h != dispatchHint || !strings.Contains(h, "ops route") || strings.Contains(h, "SENSITIVE") {
		t.Fatal(h)
	}
	for k, v := range (Object{"session_id": "ops", "cwd": s.dir, "turn_id": "", "agent_id": "child", "prompt": "修正一个错字", "stop_hook_active": true, "hook_event_name": "Other"}) {
		if h := hookTest(t, mapsWith(input, k, v)); h != "" {
			t.Fatalf("%s: %q", k, h)
		}
	}
	if h := hookTest(t, mapsWith(input, "session_id", "stranger")); h != "" {
		t.Fatal(h)
	}
	if exists(s.file(meta + "/" + usageFile)) {
		t.Fatal("prompt mutated workspace")
	}
	compact := mapsWith(input, "hook_event_name", "PostCompact")
	stop := mapsWith(input, "hook_event_name", "Stop")
	w := s.workspace("lead")
	lock, e := w.lock("workspace")
	must(t, e)
	hookTest(t, stop)
	lock()
	hookTest(t, mapsWith(compact, "trigger", "manual"))
	if exists(s.file(meta + "/" + usageFile)) {
		t.Fatal("lock or manual compaction ignored")
	}
	for range 2 {
		hookTest(t, mapsWith(compact, "trigger", "auto"))
		hookTest(t, stop)
	}
	counts := s.ok("lead", "rotation check", nil)["usage"].(Object)
	for k, v := range (Object{"turns": float64(1), "compactions": float64(1), "revision": float64(2), "last_turn": "newer"}) {
		assertField(t, counts, k, v)
	}
	// Add an older page and enrich the Stop observation, without displacing the latest cursor.
	more := Object{"backfill": true, "after": "newer", "turns": []turnSample{{ID: "older", Tools: 2}, {ID: "newer", Tools: 5, Images: 1, Characters: 400, Compactions: 1}}}
	for range 2 {
		u := s.ok("lead", "rotation check", more)["usage"].(Object)
		for k, v := range (Object{"tools": float64(7), "output_chars": float64(400), "revision": float64(3), "turns": float64(2), "compactions": float64(1), "last_turn": "newer"}) {
			assertField(t, u, k, v)
		}
	}
	file := s.file(meta + "/" + usageFile)
	data := content(t, file)
	for _, secret := range []string{"SENSITIVE", "private-log", "private-reply", "older", "自建数据库"} {
		if strings.Contains(data, secret) {
			t.Fatal("event content persisted")
		}
	}
	s.ok("lead", "rotation check", Object{"after": "newer", "turns": samples(1, 98)})
	if h := hookTest(t, input); !strings.Contains(h, "rotation check") || !strings.Contains(h, "ops route") {
		t.Fatal(h)
	}
	r := s.prepareAssigned("lead", "successor", true)
	for _, id := range []string{"lead", "successor"} {
		if h := hookTest(t, mapsWith(input, "session_id", id)); !strings.Contains(h, "rotation show") {
			t.Fatal(h)
		}
	}
	frozen := content(t, file)
	hookTest(t, mapsWith(stop, "turn_id", "handover"))
	if content(t, file) != frozen {
		t.Fatal("updated read-only session")
	}
	if len(s.ok("ops", "status", nil)["rotation"].(Object)["pending"].([]any)) != 0 {
		t.Fatal("exposed pending handover")
	}
	s.ok("lead", "rotation cancel", refInput(r))
	write(t, file, "[")
	if h := hookTest(t, input); h != dispatchHint {
		t.Fatal(h)
	}
	write(t, s.file(meta+"/workspace.yaml"), "[")
	if h := hookTest(t, input); h != dispatchHint {
		t.Fatal(h)
	}
	write(t, s.file(meta+"/"+rotationsFile), "[")
	if h := hookTest(t, input); h != "" {
		t.Fatal(h)
	}
	write(t, s.file(meta+"/"+sessionsFile), "[")
	if h := hookTest(t, input); h != "" {
		t.Fatal(h)
	}
}

func TestRotationRunningWatcher(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	watcher := s.workspace("ops")
	plan := watcher.newDeployment(scope{Order: []string{}, Jobs: map[string]job{}, Shared: []string{}, Prompts: []string{}, Blocked: []string{}, Tasks: []string{}, Args: opsPlanArgs{Restart: []string{}}})
	must(t, plan.save(watcher))
	must(t, watcher.runningWatchOwner())
	for _, ids := range [][2]string{{"ops", "ops2"}, {"ops2", "ops3"}} {
		r := s.prepareAssigned(ids[0], ids[1], false)
		if e := watcher.runningWatchOwner(); e == nil {
			t.Fatal("refreshed during handoff")
		}
		s.ok(ids[1], "rotation accept", acceptInput(r))
		s.refused(ids[0], "preview watch", Object{"once": true}, "OPERATIONS_REQUIRED")
	}
	must(t, watcher.runningWatchOwner())
	s.refused("ops3", "ops apply", Object{"id": plan.ID, "confirm": true}, "重新计划")
	if watcher.Actor != "ops3" {
		t.Fatal(watcher.Actor)
	}
	if s.workspace("stranger").runningWatchOwner() == nil {
		t.Fatal("adopted unrelated operator")
	}
}
