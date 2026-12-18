package dm

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRootRecoverWithoutOverwrite(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	l, err := w.planRoot("web", catalog{}, nil)
	must(t, err)
	v := *w
	v.saveRecord = func(name string, value any) error {
		if change, ok := value.(rootChange); ok && change.State == "verified" {
			write(t, s.file("AGENTS.md"), "new user file")
			return errInterrupted
		}
		return w.saveRecord(name, value)
	}
	err = v.relocateRoot(*l)
	wantError(t, err, "ROOT_RECOVERY_REQUIRED")
	if !errors.Is(err, errInterrupted) || content(t, s.file("AGENTS.md")) != "new user file" || content(t, s.file("repos/web/AGENTS.md")) != "team\n" {
		t.Fatal(err)
	}
	input := s.ok("lead", "init plan", nil)
	recovery := Object{"plan": input["recovery_plan"], "confirm": true}
	s.refused("lead", "init recover", recovery, "两侧并存")
	must(t, renameNew(s.file("AGENTS.md"), s.file("recovered-user-note.md")))
	write(t, s.file("repos/web/extra"), "new target file")
	s.refused("lead", "init recover", recovery, "额外条目")
	must(t, renameNew(s.file("repos/web/extra"), s.file("recovered-extra")))
	s.refused("lead", "init recover", recovery, "本地改动发生变化")
	// Preserve the additions outside the original checkout before rechecking.
	must(t, os.MkdirAll(s.file("artifacts/recovery"), 0700))
	for _, name := range []string{"recovered-user-note.md", "recovered-extra"} {
		must(t, renameNew(s.file(name), s.file("artifacts/recovery/"+name)))
	}
	s.ok("lead", "init recover", recovery)
	if content(t, s.file("AGENTS.md")) != "team\n" || content(t, s.file("artifacts/recovery/recovered-user-note.md")) != "new user file" || content(t, s.file("artifacts/recovery/recovered-extra")) != "new target file" || exists(s.file("repos/web")) {
		t.Fatal("lost data")
	}
}

func TestRootPartialRenameAndRetry(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	l, err := w.planRoot("web", catalog{}, nil)
	must(t, err)
	ch := rootChange{Layout: *l, State: "moving", Owner: w.rootOwner(*l)}
	must(t, w.save(rootCheckpoint, ch))
	dest := s.file(l.Target)
	must(t, os.MkdirAll(dest, 0700))
	must(t, renameNew(s.file("src"), filepath.Join(dest, "src")))
	// The repository still owns .git. A failed post-restore check must
	// retain the checkpoint and allow an idempotent second recovery.
	wantError(t, rejectGit(t, w, 1, "rev-parse", "--show-toplevel").restoreRoot(ch), errInterrupted.Error())
	if content(t, s.file("src/code.txt")) != "base\n" {
		t.Fatal("partial restoration")
	}
	must(t, w.restoreRoot(ch))
	if exists(dest) {
		t.Fatal("empty migration target remained")
	}
	ch, err = w.rootChange()
	must(t, err)
	if ch.State != "restored" {
		t.Fatal(ch)
	}
	wantError(t, w.restoreRoot(ch), "可恢复")
}

func TestRootDestinationAndJournalGuards(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	l, err := w.planRoot("web", catalog{}, nil)
	must(t, err)
	restore := func(p rootLayout) error {
		return w.restoreRoot(rootChange{Layout: p, State: "moving", Owner: w.rootOwner(p)})
	}
	for _, name := range []string{"repos", "worktrees", "SECRETS", "../outside", meta, ".workspace", "never-existed", "AGENTS.md"} {
		bad := *l
		bad.Entries = append([]string{name}, l.Entries...)
		wantError(t, restore(bad), "")
	}
	bad := *l
	bad.Target = "../outside"
	wantError(t, w.relocateRoot(bad), "相对路径")
	write(t, s.file("repos"), "entry")
	wantError(t, w.relocateRoot(*l), "")
	must(t, renameNew(s.file("repos"), s.file("saved")))
	write(t, s.file(l.Target), "never replace")
	wantError(t, restore(*l), "")
	wantError(t, w.relocateRoot(*l), "")
	if content(t, s.file(l.Target)) != "never replace" {
		t.Fatal("replaced destination")
	}
	must(t, renameNew(s.file(l.Target), s.file("saved-target")))
	write(t, s.file(l.Target+"/.git"), "malformed")
	wantError(t, restore(*l), "主检出")
	must(t, renameNew(s.file(l.Target+"/.git"), s.file("saved-pointer")))
	linkDir(t, t.TempDir(), s.file(l.Target+"/src"))
	wantError(t, restore(*l), "链接")
	must(t, renameNew(s.file(l.Target), s.file("saved-link")))
	linkDir(t, t.TempDir(), s.file(l.Target))
	wantError(t, restore(*l), "链接")
	if content(t, s.file("src/code.txt")) != "base\n" || !exists(s.file(".git")) {
		t.Fatal("preflight mutated checkout")
	}
}

func TestRootInterruptBeforeMove(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	c := catalog{Repos: map[string]repository{"web": {Path: "."}}}
	a := initArgs{Mode: organizeMode, Confirm: true, Catalog: c, Answers: map[string]string{"root:web": "relocate"}}
	p, e := w.reviewInit(a)
	must(t, e)
	_, e = rejectGit(t, w, 1, "check-ref-format").applyReviewedInit(a, p)
	wantError(t, e, errInterrupted.Error())
	if exists(s.file(meta)) {
		t.Fatal("migration journal before branch validation")
	}
	_, e = rejectRecord(t, w, rootCheckpoint, 1).applyReviewedInit(a, p)
	wantError(t, e, errInterrupted.Error())
	var j journal
	must(t, w.read(journalFile, &j))
	if j.State != "root_not_moved" || !exists(s.file(".git")) || exists(s.file("repos/web")) {
		t.Fatal(j)
	}
	write(t, s.file("cache/ignored/.git/config"), "nested")
	_, e = w.planRoot("web", catalog{}, nil)
	wantError(t, e, "嵌套")
	wantError(t, inspectRootTree(s.file("absent")), "")
}

func TestRootRaceWithNewDestination(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	l, e := w.planRoot("web", catalog{}, nil)
	must(t, e)
	v := *w
	v.saveRecord = func(p string, x any) error {
		if ch, ok := x.(rootChange); ok && ch.State == "moving" {
			write(t, s.file("repos/web/src/manual"), "concurrent write")
		}
		return w.saveRecord(p, x)
	}
	wantError(t, v.relocateRoot(*l), "ROOT_RECOVERY_REQUIRED")
	if content(t, s.file("src/code.txt")) != "base\n" || content(t, s.file("repos/web/src/manual")) != "concurrent write" {
		t.Fatal("overwrote a concurrent change")
	}
}

func TestRootResumeBeforeFirstRegistration(t *testing.T) {
	s, a := rootLab(t)
	a["rules"] = []string{"AGENTS.md"}
	a["conflicts"] = []initQuestion{{ID: "docs", Subject: "docs", Sources: []string{"AGENTS.md"}, Options: []string{"new", "existing"}}}
	answers := Object{"root:web": "relocate", "docs": "existing"}
	s.interrupt("lead", "init apply", s.answered(a, answers), "repositories.yaml", 1)
	if !exists(s.file("repos/web/.git")) {
		t.Fatal("expected relocated checkout")
	}
	s.fail("other", "init plan", nil)
	p := s.ok("lead", "init plan", nil)
	if p["plan"] != "" || p["relocated_repository"].(Object)["target"] != "repos/web" {
		t.Fatal(p)
	}
	s.refused("lead", "init apply", Object{"confirm": true}, "INIT_ROOT_REQUIRED")
	verified := s.ok("lead", "init apply", s.answered(a, Object{"docs": "existing"}))
	if verified["state"] != "configured" || verified["moves"].(Object)[". -> repos/web"] != "verified" {
		t.Fatal(verified)
	}
	idx, e := s.workspace("lead").conventions()
	must(t, e)
	if idx.Decisions["docs"].Question.Sources[0] != "repos/web/AGENTS.md" {
		t.Fatal(idx)
	}
}

func TestDirtyPrimaryChoiceOrder(t *testing.T) {
	s := lab(t)
	repo := s.repo("web", "main")
	write(t, filepath.Join(repo, "main.txt"), "in progress")
	a := Object{"mode": organizeMode, "catalog": catalog{Repos: map[string]repository{"web": {Path: "repos/web"}}}}
	p := s.ok("lead", "init plan", a)
	options := p["conflicts"].([]any)[0].(Object)["options"].([]any)
	if len(options) != 2 || options[0] != "adopt" || options[1] != "defer" {
		t.Fatal(p)
	}
	s.refused("lead", "init apply", s.answered(a, nil), "INIT_CHOICE_REQUIRED")
	j := s.ok("lead", "init apply", s.answered(a, Object{"branch:web": "adopt"}))
	if j["handoffs"].(Object)["web"] != "adopt" || content(t, filepath.Join(repo, "main.txt")) != "in progress" {
		t.Fatal(j)
	}
}
