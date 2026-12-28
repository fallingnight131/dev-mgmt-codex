package dm

import (
	"strings"
	"testing"
)

const usageFile = rotationDir + "activity.yaml"

func TestManualHandoffIgnoresLegacyReminder(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1001", "web")
	testSession(s, "study", "research")
	testSession(s, "inspector", "review")
	testSession(s, "debug", "troubleshooting")
	t.Chdir(s.dir)
	for _, msg := range []string{"会话轮换", "请帮我轮换当前会话", "把运维会话轮换一下", "换个新会话继续"} {
		hint := hookTest(t, Object{"cwd": s.dir, "session_id": "lead", "turn_id": "now", "hook_event_name": "UserPromptSubmit", "prompt": msg})
		if !strings.Contains(hint, "rotation show") {
			t.Fatalf("manual request not recognized: %q", msg)
		}
	}
	history := s.file(meta + "/" + usageFile)
	before := "lead:\n  turns: 9000\n  reminder:\n    pending_stage: 2\n"
	write(t, history, before)
	path := s.file(meta + "/workspace.yaml")
	cfg := content(t, path)
	cfg = strings.Replace(cfg, "session_rotation:\n", "session_rotation:\n  primary: {mode: proactive, evaluate_after_turns: 1, recommend_after_turns: 2}\n  metrics: {tools: 1}\n", 1)
	write(t, path, strings.Replace(cfg, "enabled: false", "enabled: true", 1))
	for _, id := range []string{"lead", "ops", "dev-1001", "study", "inspector", "debug"} {
		for _, prompt := range []string{"继续", "会话太卡了，你又忘了", "只是讨论会话轮换", "不轮换", "「会话轮换」", "会话轮换吗", "现在不要轮换会话"} {
			hint := hookTest(t, Object{"cwd": s.dir, "session_id": id, "turn_id": "next", "hook_event_name": "UserPromptSubmit", "prompt": prompt})
			if hint != "" {
				t.Fatalf("%s: %s", id, hint)
			}
		}
		x := s.ok(id, "rotation check", Object{"turns": []turnSample{{ID: "sample", Tools: 100000, Compactions: 200}}, "signals": []string{"latency", "quality"}, "prompt_turn": "last"})
		assertField(t, x, "claimed", false)
		assertField(t, x, "prompt", false)
		if x["usage"] != nil || x["mode"] != "manual" {
			t.Fatal(x)
		}
		b := s.ok(id, "status brief", nil)["rotation"].(Object)
		if b["check_required"] != nil || b["level"] != nil || b["mode"] != "manual" {
			t.Fatal(b)
		}
	}
	for _, cmd := range []string{"rotation defer", "rotation decide"} {
		x := s.ok("lead", cmd, Object{"choice": "rotate", "confirm": true, "revision": 1})
		assertField(t, x, "handover", false)
	}
	s.fail("dev-1001", "rotation check", Object{"session": "ops"})
	s.fail("stranger", "rotation decide", nil)
	if content(t, history) != before || exists(s.file(meta+"/"+rotationsFile)) {
		t.Fatal("retired counters affected state")
	}
}
