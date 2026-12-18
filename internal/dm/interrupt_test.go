package dm

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The helper process exits while the real workspace lock is held. Unlike a
// returned error this bypasses every deferred rollback, unlock and cleanup.
type crashPoint struct {
	Root, Actor, Operation, Record string
	Write                          int
	Input                          Object
}

func (s sandbox) interrupt(actor, op string, input Object, record string, write int) {
	t := s.t
	t.Helper()
	point, err := json.Marshal(crashPoint{s.dir, actor, op, record, write, input})
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestInterruptedOperation$")
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), "DM_TEST_INTERRUPTION="+string(point))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 86 {
		t.Fatalf("checkpoint %s #%d not reached: %v %s", record, write, err, out)
	}
	w := s.workspace(actor)
	unlock, e := w.lock("workspace")
	must(t, e)
	unlock()
}
func TestInterruptedOperation(t *testing.T) {
	data := os.Getenv("DM_TEST_INTERRUPTION")
	if data == "" {
		s := lab(t)
		write(t, s.file("notes.md"), "one copy\n")
		input := Object{"confirm": true, "moves": []move{{"notes.md", "docs/notes.md"}}}
		s.interrupt("lead", "init apply", s.initInput(input), journalFile, 3)
		var j journal
		must(t, s.workspace("lead").read(journalFile, &j))
		if j.Moves["notes.md -> docs/notes.md"] != "moving" || exists(s.file("notes.md")) || content(t, s.file("docs/notes.md")) != "one copy\n" {
			t.Fatal("bad migration checkpoint")
		}
		for range 2 {
			if s.initProject(input)["state"] != "configured" {
				t.Fatal("did not resume")
			}
		}
		must(t, s.workspace("lead").read(journalFile, &j))
		if j.Moves["notes.md -> docs/notes.md"] != "verified" || content(t, s.file("docs/notes.md")) != "one copy\n" {
			t.Fatal("migration not idempotent")
		}
		write(t, s.file("notes.md"), "new user file")
		s.fail("lead", "init plan", Object{"mode": organizeMode, "moves": input["moves"]})
		if content(t, s.file("notes.md")) != "new user file" || content(t, s.file("docs/notes.md")) != "one copy\n" {
			t.Fatal("overwrote a file on replay")
		}
		return
	}
	var point crashPoint
	must(t, json.Unmarshal([]byte(data), &point))
	cwd, err := os.Getwd()
	must(t, err)
	if !samePath(cwd, point.Root) || filepath.Base(cwd) != "project 测试" || os.Getenv("GIT_ALLOW_PROTOCOL") != "file" {
		t.Fatal("not a test sandbox")
	}
	w := sandbox{t, cwd}.workspace(point.Actor)
	release, err := w.lock("workspace")
	must(t, err)
	defer release()
	w.saveRecord = func(path string, val any) error {
		if w.rel(path) == meta+"/"+point.Record {
			point.Write--
			if point.Write == 0 {
				os.Exit(86)
			}
		}
		return saveYAML(path, val)
	}
	input, err := json.Marshal(point.Input)
	must(t, err)
	_, err = actions[point.Operation](w, input)
	t.Fatalf("expected interruption, operation ended: %v", err)
}
