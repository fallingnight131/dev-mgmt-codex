package dm

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func readLayoutRequest(t *testing.T, in Object) initArgs {
	t.Helper()
	raw, err := json.Marshal(in)
	must(t, err)
	var a initArgs
	must(t, json.Unmarshal(raw, &a))
	return a
}

func TestLayoutRootPathspecIsolation(t *testing.T) {
	s, a := rootLab(t)
	write(t, s.file(".agent/ops.yml"), "entry: run")
	// The launcher can use literal paths for staging. Root snapshot exclusions
	// must still work when the lock and local metadata appear during apply.
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	t.Setenv("GIT_ICASE_PATHSPECS", "1")
	s.ok("lead", "init apply", s.answered(a, Object{"root:web": "relocate", "branch:web": "defer"}))
	if content(t, s.file(".agent/ops.yml")) != "entry: run" || content(t, s.file("repos/web/src/code.txt")) != "base\n" || exists(s.file("repos/web/.dev-mgmt")) {
		t.Fatal("management paths crossed repository boundary")
	}
}

func TestLayoutReorganizationRecovery(t *testing.T) {
	// Journal writes cover prepare, move intent, verification, link update,
	// empty directory removal, and final publication.
	for n, record := range []string{journalFile, journalFile, journalFile, journalFile, journalFile, journalFile, conventionsFile} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s := lab(t)
			write(t, s.file("README.md"), "[team](old/AGENTS.md)\n")
			write(t, s.file("old/AGENTS.md"), "team")
			s.initProject(nil)
			w := s.workspace("lead")
			in := Object{"reorganize": true, "moves": []move{{"old/AGENTS.md", "docs/old/team.md"}}, "path_updates": []pathUpdate{{File: "README.md", From: "old/AGENTS.md", To: "docs/old/team.md", Count: 1}}, "remove_empty": []string{"old"}}
			answers := Object{"layout:empty": "remove", "paths:update": "update"}
			a := readLayoutRequest(t, s.answered(in, answers))
			nth := n + 1
			if record == conventionsFile {
				nth = 1
			}
			_, err := applyInit(rejectRecord(t, w, record, nth), a)
			wantError(t, err, errInterrupted.Error())
			if n > 0 {
				state := s.ok("lead", "status", nil)
				if state["pending_layout"] == nil || state["completion"] != "pending" {
					t.Fatal("missing recovery scope")
				}
				s.refused("lead", "init apply", s.answered(Object{"reorganize": true}, nil), "pending_layout")
			}
			if content(t, s.file("README.md")) == "[team](docs/old/team.md)\n" {
				delete(answers, "paths:update")
			}
			s.ok("lead", "init apply", s.answered(in, answers))
			if content(t, s.file("README.md")) != "[team](docs/old/team.md)\n" || exists(s.file("old")) || content(t, s.file("docs/old/team.md")) != "team" || s.ok("lead", "status", nil)["pending_layout"] != nil {
				t.Fatal("recovery broke scope or data")
			}
			c, e := w.conventions()
			must(t, e)
			if c.Sources["docs/old/team.md"] == "" || c.Sources["README.md"] != digest([]byte(content(t, s.file("README.md")))) {
				t.Fatal("failed to recover moved guide", c)
			}
		})
	}
}

func TestLayoutProtectionAfterReview(t *testing.T) {
	s := lab(t)
	write(t, s.file("old/guide.md"), "guide")
	write(t, s.file("sample.md"), "sample")
	s.initProject(nil)
	w := s.workspace("lead")
	retain := Object{"reorganize": true, "retain": map[string]string{"old": "legacy"}}
	a := readLayoutRequest(t, s.answered(retain, Object{"layout:retain:old": "retain"}))
	p, err := w.confirmInit(a)
	must(t, err)
	write(t, s.file("old/new"), "new")
	_, err = w.applyReviewedInit(a, p)
	wantError(t, err, "STALE_PLAN")
	s.ok("lead", "init apply", s.answered(retain, Object{"layout:retain:old": "retain"}))
	req := Object{"reorganize": true, "moves": []move{{"old", "docs/old"}}}
	old := s.answered(req, nil)
	write(t, s.file("old/guide.md"), "changes while confirming")
	s.refused("lead", "init apply", old, "STALE_PLAN")
	s.ok("lead", "init apply", s.answered(req, nil))
	var j journal
	must(t, w.read(journalFile, &j))
	if j.Retained["old"] != "" || j.Reviewed["old"].Scope != "" {
		t.Fatal("retained stale path", j)
	}
	must(t, os.Remove(s.file(meta+"/"+journalFile)))
	s.ok("lead", "init apply", s.answered(Object{"reorganize": true, "retain": map[string]string{"sample.md": "documentation"}}, Object{"layout:retain:sample.md": "retain"}))
	brokenRecord(t, w, conventionsFile, func() error { return w.finishLayout(initArgs{}, initReview{}, &j) })
	brokenRecord(t, w, journalFile, func() error { _, e := resolveRuntime(w, runtimeDecision{}); return e })
	write(t, s.file("backup/guide.md"), "private guide")
	must(t, w.save(conventionsFile, conventionIndex{Decisions: map[string]initDecision{"rules": {Question: initQuestion{Sources: []string{"backup/guide.md"}}}}}))
	s.refused("lead", "init plan", Object{"reorganize": true, "moves": []move{{"backup", localBackups + "original"}}}, "规范")
	_, err = w.reviewUpdates([]pathUpdate{{File: localRuntime + "config.md"}}, nil, j)
	wantError(t, err, "本机存储")
}

func TestLayoutRuntimeBusy(t *testing.T) {
	s, req, answers := handoffFixture(t)
	w := s.workspace("lead")
	for _, name := range []string{endpointsFile, instancesFile, acceptanceFile, "state/operations/deployments/example.yaml"} {
		brokenRecord(t, w, name, func() error { return w.runtimeIdle(false, nil) })
	}
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{ID: "active"}}))
	s.refused("lead", "init apply", s.answered(req, answers), "正在验收")
	must(t, w.save(acceptanceFile, acceptance{}))
	code := version{Input: composition{Bases: map[string]target{}, Tasks: []inputTask{}}, Heads: map[string]string{"app": strings.Repeat("a", 40)}}
	code.ID = "preview-" + fingerprint(code.Input)[:24]
	run := &instanceRun{Code: code, Target: runTarget{ID: "red", Profile: "local"}, Directories: map[string]string{"app": "worktrees/integration/red/app"}}
	live := instances{"red": {Run: run, Profile: "local", Version: code.ID}}
	must(t, w.save(instancesFile, live))
	s.refused("lead", "init apply", s.answered(req, answers), "运行实例 red")
	must(t, w.save(instancesFile, instances{}))
	s.fail("lead", "init plan", Object{"reorganize": true, "runtime": req["runtime"]})
	a := readLayoutRequest(t, s.answered(req, answers))
	_, err := applyInit(rejectRecord(t, w, journalFile, 1), a)
	wantError(t, err, errInterrupted.Error())
	s.ok("lead", "init apply", s.answered(req, answers))
	info := s.ok("operator", "ops discover", Object{"profile": "local"})
	if info["candidates"].(Object)["web"].([]any)[0] != "compose" {
		t.Fatal(info)
	}
	release, e := w.lock("preview-watch")
	must(t, e)
	s.refused("lead", "init runtime", s.runtimeDecision("lead", "rollback"), "BUSY")
	release()
	must(t, w.save(instancesFile, live))
	s.refused("lead", "init runtime", s.runtimeDecision("lead", "rollback"), "运行实例")
	must(t, w.save(instancesFile, instances{}))
	var j journal
	must(t, w.read(journalFile, &j))
	p := initReview{Inspection: layoutInspection{Runtime: []string{"demo-local"}, Local: []string{"snapshots"}}, Updates: j.Transfer.Edits}
	wantError(t, w.planRuntime(a, j, &p), "旧迁移")
	wantError(t, rejectRecord(t, w, journalFile, 1).rollbackRuntime(&j), errInterrupted.Error())
	v := *w
	v.saveRecord = func(path string, x any) error {
		err := w.saveRecord(path, x)
		write(t, s.file("README.md"), "concurrent")
		return err
	}
	wantError(t, v.rollbackRuntime(&j), "回退中引用发生变化")
	if content(t, s.file("README.md")) != "concurrent" || !exists(s.file(localRuntime+"demo-local")) {
		t.Fatal("concurrent edit lost")
	}
	wantError(t, s.workspace("operator").runtimeOwner(), "INIT_RUNTIME_PENDING")
}

func TestLayoutVerifyRecovery(t *testing.T) {
	s, req, answers := handoffFixture(t)
	s.ok("lead", "init apply", s.answered(req, answers))
	w := s.workspace("lead")
	var j journal
	must(t, w.read(journalFile, &j))
	decision := runtimeDecision{Plan: fingerprint([]any{w.Root, w.Actor, j}), Action: "verify", Evidence: "checked", Confirm: true}
	_, err := resolveRuntime(rejectRecord(t, w, journalFile, 1), decision)
	wantError(t, err, errInterrupted.Error())
	brokenRecord(t, w, conventionsFile, func() error { _, e := resolveRuntime(w, decision); return e })
	s.refused("lead", "init runtime", s.runtimeDecision("lead", "rollback"), "只能 verify")
	if s.ok("lead", "init runtime", s.runtimeDecision("lead", "verify"))["runtime"].(Object)["state"] != "verified" {
		t.Fatal("failed to resume verification")
	}
}

func TestLayoutRuntimeCheckpointGuards(t *testing.T) {
	s, req, answers := handoffFixture(t)
	s.ok("lead", "init apply", s.answered(req, answers))
	w := s.workspace("lead")
	for _, damage := range []func(*journal){
		func(j *journal) { j.Moves = nil },
		func(j *journal) { j.Transfer.Links = nil },
		func(j *journal) { j.Transfer.Edits["bogus"] = reviewedFile{Path: "other.md"} },
		func(j *journal) { j.Transfer.Edits["missing.md"] = reviewedFile{Path: "missing.md"} },
	} {
		var j journal
		must(t, w.read(journalFile, &j))
		damage(&j)
		wantError(t, w.rollbackRuntime(&j), "")
		if !exists(s.file(localRuntime+"demo-local")) || exists(s.file("demo-local")) {
			t.Fatal("moved on incomplete rollback data")
		}
	}
	linkDir(t, t.TempDir(), s.file(localRuntime+"demo-local/foreign"))
	s.refused("lead", "init runtime", s.runtimeDecision("lead", "rollback"), "链接")
}
