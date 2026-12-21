package dm

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func reminderAnswer(x Object, turn, choice string) Object {
	return Object{"prompt_turn": turn, "stage": x["stage"], "revision": x["usage"].(Object)["revision"], "choice": choice, "confirm": true}
}

// Every s.ok starts a fresh CLI invocation. No decision may depend on the
// agent remembering that an earlier prompt was displayed or answered.
func TestRotationReminderLifecycle(t *testing.T) {
	s := lab(t)
	s.initProject(Object{"operations_session": "ops"})
	t.Chdir(s.dir)
	check := func(a Object) Object { t.Helper(); return s.ok("lead", "rotation check", a) }
	hint := func(id, prompt string) string {
		t.Helper()
		return hookTest(t, Object{"hook_event_name": "UserPromptSubmit", "cwd": s.dir, "session_id": "lead", "turn_id": id, "prompt": prompt})
	}
	claim := func(turn string, stage int) Object {
		t.Helper()
		x := check(Object{"prompt_turn": turn})
		assertField(t, x, "stage", float64(stage))
		assertField(t, x, "claimed", true)
		return reminderAnswer(x, turn, "continue")
	}
	h := check(Object{"turns": []turnSample{{ID: "t1", Compactions: 10}}})
	assertField(t, h, "stage", float64(1))
	assertField(t, h, "claimed", false)
	assertField(t, h["usage"].(Object)["rotation_reminder"].(Object), "pending_stage", float64(1))
	for _, turn := range []string{"missed", "popup"} {
		if v := hint(turn, "继续"); !strings.Contains(v, "prompt_turn="+turn) || !strings.Contains(v, "rotation decide") {
			t.Fatal(v)
		}
	}
	// Busy checks do not reserve a popup. Neither a plain check nor a
	// suppressed, skipped, failed or unanswered prompt completes a stage.
	assertField(t, check(Object{"prompt_turn": "popup", "busy": "rollback"}), "claimed", false)
	old := claim("popup", 1)
	assertField(t, check(Object{"prompt_turn": "popup"}), "blocked_by", "already_prompted")
	if hint("popup", "会话卡顿") != "" || !strings.Contains(hint("retry", "继续"), "rotation check") {
		t.Fatal("missed retry or repeated a popup in the same turn")
	}
	first := claim("retry", 1)
	s.fail("lead", "rotation decide", old)
	for k, v := range (Object{"stage": 2, "choice": "skip", "revision": 0, "confirm": false, "prompt_turn": "wrong"}) {
		s.fail("lead", "rotation decide", mapsWith(first, k, v))
	}
	// An unrelated hook landing while the popup is open cannot eat the answer.
	hookTest(t, Object{"hook_event_name": "PostCompact", "trigger": "auto", "turn_id": "retry", "cwd": s.dir, "session_id": "lead"})
	done := s.ok("lead", "rotation decide", first)["rotation_reminder"].(Object)
	assertField(t, done, "completed_stage", float64(1))
	assertField(t, done, "pending_stage", float64(0))
	assertField(t, done, "last_decision", "continue")
	assertField(t, done, "decided_at_turn", float64(1))
	if done["decided_at"] == "" || done["triggered_by"].([]any)[0] != "compactions" {
		t.Fatal(done)
	}
	s.fail("lead", "rotation decide", first)
	// Every other first-stage threshold now passes at once.
	batch := samples(1, 99)
	batch[0].Tools = 2000
	batch[0].Characters = 200000
	for i := 30; i < len(batch); i++ {
		batch[i].Images = 0
	}
	x := check(Object{"turns": batch, "after": "t1", "milestone": "delivery"})
	assertField(t, x, "reason", "waiting_second_stage")
	assertField(t, x, "prompt", false)
	if hint("quiet", "继续") != "" {
		t.Fatal("reopened stage one")
	}
	assertField(t, s.ok("lead", "status brief", nil)["rotation"].(Object), "completed_stage", float64(1))
	y := check(Object{"turns": []turnSample{{ID: "t101", Tools: 2000}}, "after": "turn-099"})
	assertField(t, y, "reason", "tools")
	assertField(t, y, "level", "strong")
	second := claim("second", 2)
	done = s.ok("lead", "rotation decide", second)["rotation_reminder"].(Object)
	assertField(t, done, "completed_stage", float64(2))
	assertField(t, done, "last_decision", "continue")
	assertField(t, done, "pending_stage", float64(0))
	if done["triggered_by"].([]any)[0] != "tools" {
		t.Fatal(done)
	}
	silent := check(Object{"after": "t101", "turns": samples(102, 127), "milestone": "next", "prompt_turn": "silent"})
	assertField(t, silent, "reason", "completed")
	assertField(t, silent, "claimed", false)
	if hint("quiet2", "继续") != "" || hint("web", "页面加载很慢") != "" {
		t.Fatal("unrequested notification")
	}
	if v := hint("feedback", "这个会话卡顿，你又忘了"); !strings.Contains(v, "signals") {
		t.Fatal(v)
	}
	feedback := check(Object{"signals": []string{"quality"}, "prompt_turn": "feedback"})
	assertField(t, feedback, "stage", float64(0))
	assertField(t, feedback, "claimed", true)
	s.ok("lead", "rotation decide", reminderAnswer(feedback, "feedback", "continue"))
	assertField(t, check(nil), "reason", "completed")
	assertField(t, check(Object{"manual": true, "prompt_turn": "feedback"}), "prompt", true)
	assertField(t, check(Object{"session": "ops", "turns": []turnSample{{ID: "t1", Compactions: 10}}}), "stage", float64(1))
	if data := content(t, s.file(meta+"/"+usageFile)); strings.Contains(data, "这个会话") || strings.Contains(data, "popup") || strings.Contains(data, "retry") {
		t.Fatal("stored prompt or plaintext popup ID")
	}
}

func TestRotationReminderEscalation(t *testing.T) {
	s := lab(t)
	s.initProject(Object{"operations_session": "ops"})
	first := s.ok("ops", "rotation check", Object{"turns": []turnSample{{ID: "t", Tools: 2000}}, "prompt_turn": "c1"})
	second := s.ok("ops", "rotation check", Object{"after": "t", "turns": []turnSample{{ID: "t", Tools: 4000}}, "prompt_turn": "c2"})
	assertField(t, second, "stage", float64(2))
	assertField(t, second, "claimed", true)
	s.fail("ops", "rotation decide", reminderAnswer(first, "c1", "continue"))
	accept := reminderAnswer(second, "c2", "rotate")
	s.fail("lead", "rotation decide", mapsWith(accept, "session", "ops"))
	s.fail("ops", "rotation decide", mapsWith(accept, "session", "lead"))
	before := content(t, s.file(meta+"/"+sessionsFile))
	chosen := s.ok("ops", "rotation decide", accept)["rotation_reminder"].(Object)
	assertField(t, chosen, "last_decision", "rotate")
	if content(t, s.file(meta+"/"+sessionsFile)) != before || exists(s.file(meta+"/"+rotationsFile)) {
		t.Fatal("a popup answer transferred a writer")
	}
	r := s.prepareAssigned("ops", "new-ops", false)
	s.ok("new-ops", "rotation accept", acceptInput(r))
	x := s.ok("new-ops", "rotation check", nil)
	u := x["usage"].(Object)
	assertField(t, u, "turns", float64(0))
	assertField(t, u["rotation_reminder"].(Object), "completed_stage", float64(0))
	assertField(t, x, "prompt", false)
	s.fail("ops", "rotation decide", accept)
	y := s.ok("lead", "rotation check", Object{"turns": []turnSample{{ID: "t", Characters: 400000}}, "prompt_turn": "direct"})
	assertField(t, y, "stage", float64(2))
	s.ok("lead", "rotation decide", reminderAnswer(y, "direct", "continue"))
	assertField(t, s.ok("lead", "rotation check", nil), "reason", "completed")
}

func TestRotationReminderInterrupted(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	w := s.workspace("lead")
	req := rotationCheck{PromptTurn: "offer", Turns: []turnSample{{ID: "short", Compactions: 10}}}
	_, err := checkRotation(rejectRecord(t, w, usageFile, 1), req)
	if !errors.Is(err, errInterrupted) || exists(s.file(meta+"/"+usageFile)) {
		t.Fatal(err)
	}
	_, err = checkRotation(w, req)
	must(t, err)
	answer := rotationDecision{PromptTurn: "offer", Choice: "continue", Stage: 1, Revision: 1, Confirm: true}
	_, err = decideRotation(rejectRecord(t, w, usageFile, 1), answer)
	if !errors.Is(err, errInterrupted) {
		t.Fatal(err)
	}
	assertField(t, s.ok("lead", "rotation check", nil), "stage", float64(1))
	r := s.prepareAssigned("lead", "new-lead", false)
	s.fail("lead", "rotation decide", reminderAnswer(s.ok("lead", "rotation check", nil), "offer", "continue"))
	s.ok("lead", "rotation cancel", refInput(r))
	_, err = decideRotation(w, answer)
	must(t, err)
	assertField(t, s.ok("lead", "rotation check", nil), "stage", float64(0))
	write(t, s.file(meta+"/"+usageFile), "[")
	_, err = decideRotation(w, answer)
	wantError(t, err, "")
}

func TestRotationUpgradeAndImageTurns(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	file := s.file(meta + "/workspace.yaml")
	settings := content(t, file)
	want := s.workspace("lead").Config.Rotation.Metrics
	legacy := strings.NewReplacer("compactions: {evaluate: 10, recommend: 20}", "compactions: {evaluate: 3, recommend: 6}", "tools: {evaluate: 2000, recommend: 4000}", "tools: {evaluate: 500, recommend: 1000}", "output_chars: {evaluate: 200000, recommend: 400000}", "output_chars: {evaluate: 100000, recommend: 200000}", "image_turns: {evaluate: 30, recommend: 60}", "images: {evaluate: 40, recommend: 80}").Replace(settings)
	write(t, file, legacy)
	if c := s.workspace("lead").Config.Rotation.Metrics; c != want || content(t, file) != legacy {
		t.Fatal(c)
	}
	custom := strings.NewReplacer("evaluate: 3, recommend: 6", "evaluate: 0, recommend: 0", "evaluate: 500, recommend: 1000", "evaluate: 500, recommend: 1200", "evaluate: 40, recommend: 80", "evaluate: 22, recommend: 33").Replace(legacy)
	write(t, file, custom)
	c := s.workspace("lead").Config.Rotation.Metrics
	if c.ImageTurns != (rotationThreshold{22, 33}) || c.Compactions != (rotationThreshold{}) || c.Tools != (rotationThreshold{500, 1200}) || c.Characters != want.Characters {
		t.Fatal(c)
	}
	for _, bad := range []string{"image_turns: {evaluate: 1, recommend: 2}\n    images: {evaluate: 2, recommend: 3}", "tools: xyz"} {
		write(t, file, strings.Replace(settings, "image_turns: {evaluate: 30, recommend: 60}", bad, 1))
		s.fail("lead", "rotation check", nil)
	}
	write(t, file, legacy)
	// Raw images and the per-turn digest are the only legacy image data.
	path := s.file(meta + "/" + usageFile)
	write(t, path, fmt.Sprintf("lead:\n  turns: 1\n  images: 120\n  last_turn: t\n  seen:\n    %s: {counted: true, images: 120}\n", digest([]byte("t"))))
	old := content(t, path)
	for range 2 {
		x := s.ok("lead", "rotation check", nil)
		assertField(t, x, "prompt", false)
		assertField(t, x["usage"].(Object), "image_turns", float64(1))
	}
	if content(t, path) != old {
		t.Fatal("read-only upgrade rewrote history")
	}
	x := s.ok("lead", "rotation check", Object{"after": "t", "turns": samples(1, 28)})
	assertField(t, x, "stage", float64(0))
	data := Object{"after": "turn-028", "backfill": true, "turns": []turnSample{{ID: "t", Images: 200}, {ID: "other", Images: 0}, {ID: "other", Images: 5}}}
	for range 2 {
		x = s.ok("lead", "rotation check", data)
		assertField(t, x, "stage", float64(1))
		assertField(t, x, "reason", "image_turns")
		assertField(t, x["usage"].(Object), "image_turns", float64(30))
		assertField(t, x["usage"].(Object), "images", float64(233))
	}
	x = s.ok("lead", "rotation check", Object{"after": "turn-028", "turns": samples(29, 30)})
	assertField(t, x, "stage", float64(2))
	assertField(t, x["usage"].(Object), "image_turns", float64(60))
}

func TestRotationRoleBoundaries(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	c := s.workspace("lead").Config.Rotation
	for role, low := range map[string]int{"primary": 100, "operations": 100, "development": 150, "research": 150} {
		for _, step := range []struct{ n, stage int }{{low - 1, 0}, {low, 1}, {2*low - 1, 1}, {2 * low, 2}, {1000, 2}} {
			for done := 0; done <= 2; done++ {
				u := rotationUsage{Turns: step.n, Reminder: rotationReminder{CompletedStage: done}}
				x := c.advice(session{Role: role}, u, rotationCheck{}, "")
				expected := step.stage
				if expected <= done {
					expected = 0
				}
				if x["stage"] != expected || x["prompt"] != (expected > 0) {
					t.Fatal(role, step, done, x)
				}
			}
		}
	}
}

func TestRotationToolEvidence(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	check := func(a Object) Object { return s.ok("lead", "rotation check", a)["usage"].(Object) }
	calls := []string{"call_uniqueA", "call_uniqueA", "call_uniqueB", "call_uniqueA"}
	sample := turnSample{ID: "t", ToolCallIDs: calls}
	first := check(Object{"turns": []turnSample{sample}})
	assertField(t, first, "tools", float64(2))
	sample.ToolCallIDs = append(calls, "call_uniqueC")
	second := Object{"turns": []turnSample{sample}, "after": "t", "backfill": true}
	for range 2 {
		u := check(second)
		assertField(t, u, "tools", float64(3))
		assertField(t, u, "revision", float64(2))
	}
	if strings.Contains(content(t, s.file(meta+"/"+usageFile)), "call_unique") {
		t.Fatal("tool call IDs persisted")
	}
	for _, bad := range []turnSample{{ID: "t", Tools: 2, ToolCallIDs: calls}, {ID: "t", ToolCallIDs: []string{"bad/id"}}} {
		s.fail("lead", "rotation check", Object{"after": "t", "turns": []turnSample{bad}})
	}
	assertField(t, check(nil), "tools", float64(3))
}

func TestRotationReminderEvidenceGuards(t *testing.T) {
	s := lab(t)
	s.initProject(Object{})
	w := s.workspace("lead")
	x := s.ok("lead", "rotation check", Object{"turns": []turnSample{{ID: "a", Tools: 2000}}, "prompt_turn": "p"})
	decision := rotationDecision{PromptTurn: "p", Choice: "continue", Stage: 1, Revision: 1, Confirm: true}
	write(t, s.file(meta+"/"+rotationsFile), "[")
	_, err := decideRotation(w, decision)
	wantError(t, err, "")
	write(t, s.file(meta+"/"+rotationsFile), "{}")
	s.ok("lead", "rotation decide", reminderAnswer(x, "p", "continue"))
	for _, r := range []rotationReminder{{CompletedStage: 3}, {CompletedStage: 1, PendingStage: 1}, {Offer: &rotationOffer{Stage: 5}}, {LastDecision: "skipped"}} {
		must(t, w.save(usageFile, usageIndex{"lead": {Reminder: r}}))
		s.refused("lead", "rotation check", nil, "activity.yaml")
	}
}
