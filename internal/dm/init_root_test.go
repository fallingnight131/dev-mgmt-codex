package dm

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func rootLab(t *testing.T) (sandbox, Object) {
	s := lab(t)
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	write(t, s.file("src/code.txt"), "base\n")
	write(t, s.file("AGENTS.md"), "team\n")
	write(t, s.file(".gitignore"), ".env.local\n.workspace/\n.worktrees/\n")
	gitTest(t, s.dir, "add", ".")
	gitTest(t, s.dir, "commit", "-qm", "base")
	a := Object{"mode": organizeMode, "catalog": Object{"repositories": Object{"web": Object{"path": "."}}}}
	return s, a
}

func TestRootReorganize(t *testing.T) {
	s, a := rootLab(t)
	gitTest(t, s.dir, "switch", "-qc", "feat/product-selection")
	gitTest(t, s.dir, "commit", "--allow-empty", "-qm", "local commit")
	id := gitTest(t, s.dir, "rev-parse", "HEAD")
	write(t, s.file("src/code.txt"), "index\n")
	gitTest(t, s.dir, "add", "src/code.txt")
	write(t, s.file("src/code.txt"), "work\n")
	write(t, s.file("草稿.txt"), "untracked")
	write(t, s.file(".env.local"), "ignored\n")
	write(t, s.file(".workspace/info"), "local")
	write(t, s.file("local-folder/note"), "private")
	write(t, s.file("docs/README.md"), "workspace navigation")
	write(t, s.file("Secrets/test.txt"), "retained")
	trees := []string{".worktrees/export", ".workspace/owner/runtime/check", "worktrees/legacy/a"}
	for _, name := range trees {
		gitTest(t, s.dir, "worktree", "add", "--detach", "-q", s.file(name), "main")
		write(t, s.file(name+"/draft"), "still in use")
	}
	a["root_keep"] = []string{"local-folder"}
	a["conflicts"] = []initQuestion{{ID: "tests", Subject: "tests", Sources: []string{"AGENTS.md"}, Options: []string{"a", "b"}}}
	initial := s.ok("lead", "init plan", nil)
	if initial["mode_question"].(Object)["recommended"] != organizeMode || initial["plan"] != "" {
		t.Fatal(initial)
	}
	ans := Object{"branch:web": "adopt", "tests": "b", "root:web": "relocate"}
	plan := s.ok("lead", "init plan", a)
	layout := plan["root_repository"].(Object)
	if layout["target"] != "repos/web" || len(layout["linked_worktrees"].([]any)) != 3 {
		t.Fatal(layout)
	}
	input := mapsWith(mapsWith(mapsWith(a, "confirm", true), "plan", plan["plan"]), "answers", Object{"branch:web": "adopt", "tests": "b"})
	s.refused("lead", "init apply", input, "INIT_CHOICE_REQUIRED")
	if exists(s.file(meta)) || exists(s.file("repos")) {
		t.Fatal("unconfirmed migration")
	}
	input["answers"] = ans
	write(t, s.file("草稿.txt"), "revised")
	s.refused("lead", "init apply", input, "STALE_PLAN")
	j := s.ok("lead", "init apply", s.answered(a, ans))
	if j["state"] != "pending_takeover" || j["handoffs"].(Object)["web"] != "adopt" || j["moves"].(Object)[". -> repos/web"] != "verified" {
		t.Fatal(j)
	}
	p := s.file("repos/web")
	if exists(s.file(".git")) || exists(s.file("src")) || gitTest(t, p, "rev-parse", "HEAD") != id || gitTest(t, p, "branch", "--show-current") != "feat/product-selection" || gitTest(t, p, "show", ":src/code.txt") != "index" {
		t.Fatal("original checkout not preserved")
	}
	for name, want := range map[string]string{
		"repos/web/src/code.txt": "work\n", "repos/web/AGENTS.md": "team\n", "repos/web/草稿.txt": "revised", "repos/web/.env.local": "ignored\n",
		"docs/README.md": "workspace navigation", ".workspace/info": "local", "Secrets/test.txt": "retained", "local-folder/note": "private",
	} {
		if content(t, s.file(name)) != want {
			t.Fatal(name)
		}
	}
	for _, path := range trees {
		if !samePath(gitTest(t, s.file(path), "rev-parse", "--path-format=absolute", "--git-common-dir"), filepath.Join(p, ".git")) || content(t, s.file(path+"/draft")) != "still in use" {
			t.Fatal(path)
		}
	}
	w := s.workspace("lead")
	c, e := w.catalog()
	must(t, e)
	index, e := w.conventions()
	must(t, e)
	if c.Repos["web"].Path != "repos/web" || index.Decisions["tests"].Question.Sources[0] != "repos/web/AGENTS.md" {
		t.Fatal(c, index)
	}
	s.ok("lead", "init apply", s.answered(Object{"mode": organizeMode}, Object{"branch:web": "defer"}))
	if exists(s.file("repos/web/repos")) {
		t.Fatal("nested twice")
	}
	s.ok("lead", "identity add", Object{"id": "test", "name": "Tester", "email": "test@example.invalid", "confirm": true})
	s.ok("lead", "identity use", Object{"id": "test", "confirm": true})
	s.ok("lead", "task adopt", Object{"id": "42", "title": "接续原有分支", "repositories": Object{"web": Object{"branch": "feat/product-selection"}}, "confirm": true})
	taskTree := s.tree("42", "web")
	if gitTest(t, p, "branch", "--show-current") != "main" || gitTest(t, p, "status", "--porcelain") != "" || content(t, filepath.Join(p, ".env.local")) != "ignored\n" ||
		gitTest(t, taskTree, "rev-parse", "HEAD") != id || gitTest(t, taskTree, "show", ":src/code.txt") != "index" || content(t, filepath.Join(taskTree, "src/code.txt")) != "work\n" || content(t, filepath.Join(taskTree, "草稿.txt")) != "revised" {
		t.Fatal("task handoff lost local work")
	}
	done := s.ok("lead", "init apply", s.answered(Object{"mode": organizeMode}, nil))
	if done["state"] != "configured" || done["completion"] != "pending" {
		t.Fatal(done)
	}
}

func TestRootLegacyAndCrash(t *testing.T) {
	s, a := rootLab(t)
	// An earlier installation registered the root in place.
	s.ok("lead", "init apply", s.answered(a, Object{"root:web": "keep"}))
	original := content(t, s.file(meta+"/workspace.yaml"))
	input := s.answered(Object{"mode": organizeMode}, Object{"root:web": "relocate"})
	s.fail("other", "init apply", input)
	s.interrupt("lead", "init apply", input, rootCheckpoint, 2)
	if exists(s.file(".git")) || !exists(s.file("repos/web/.git")) {
		t.Fatal("not interrupted after renames")
	}
	data := s.ok("lead", "init plan", nil)
	if data["recovery_plan"] == nil {
		t.Fatal(data)
	}
	recovery := Object{"plan": data["recovery_plan"], "confirm": true}
	s.refused("lead", "task allocate", Object{}, "ROOT_RECOVERY_REQUIRED")
	s.fail("lead", "init recover", Object{})
	s.fail("lead", "init recover", mapsWith(recovery, "plan", "bad"))
	s.fail("other", "init recover", recovery)
	s.fail("lead", "init apply", input)
	s.ok("lead", "init recover", recovery)
	if !exists(s.file(".git")) || exists(s.file("repos/web")) {
		t.Fatal("invalid rollback")
	}
	s.fail("lead", "init recover", recovery)
	s.ok("lead", "init apply", s.answered(Object{}, Object{"root:web": "relocate"}))
	if content(t, s.file(meta+"/workspace.yaml")) != original || !exists(s.file("repos/web/.git")) {
		t.Fatal("legacy configuration lost")
	}
}

func TestRootRollback(t *testing.T) {
	s, _ := rootLab(t)
	w := s.workspace("lead")
	plan, e := w.planRoot("web", catalog{}, nil)
	must(t, e)
	v := rejectRecord(t, w, rootCheckpoint, 2)
	if e = v.relocateRoot(*plan); !errors.Is(e, errInterrupted) || !strings.Contains(e.Error(), "已恢复") {
		t.Fatal(e)
	}
	if !exists(s.file(".git")) || exists(s.file("repos/web")) || content(t, s.file("src/code.txt")) != "base\n" {
		t.Fatal("failed rollback")
	}
	wantError(t, rejectRecord(t, w, rootCheckpoint, 1).relocateRoot(*plan), errInterrupted.Error())
	write(t, s.file("existing"), "preserved")
	if renameNew(s.file("AGENTS.md"), s.file("existing")) == nil || content(t, s.file("existing")) != "preserved" {
		t.Fatal("existing overwritten")
	}
	if !slices.Contains(plan.Entries, "AGENTS.md") {
		t.Fatal(plan)
	}
}

func TestRootResumeCatalog(t *testing.T) {
	s, a := rootLab(t)
	s.ok("lead", "init apply", s.answered(a, Object{"root:web": "keep"}))
	input := s.answered(Object{}, Object{"root:web": "relocate"})
	s.interrupt("lead", "init apply", input, "repositories.yaml", 1)
	if exists(s.file(".git")) {
		t.Fatal("expected moved root")
	}
	s.ok("lead", "init apply", s.answered(Object{}, nil))
	if x, _, err := s.workspace("lead").repo("web"); err != nil || x.Path != "repos/web" {
		t.Fatal(x, err)
	}
}

func TestRootNoSilentRegistration(t *testing.T) {
	s, a := rootLab(t)
	for _, mode := range []string{organizeMode, freshMode} {
		req := Object{"mode": mode}
		if p := s.ok("lead", "init plan", req); p["plan"] != "" {
			t.Fatal(p)
		}
		s.refused("lead", "init apply", mapsWith(req, "confirm", true), "INIT_ROOT_REQUIRED")
	}
	s.fail("lead", "init plan", mapsWith(a, "root_keep", []string{"../unsafe"}))
	s.fail("lead", "init plan", mapsWith(a, "root_keep", []string{"src"}))
	s.fail("lead", "init plan", mapsWith(mapsWith(a, "mode", inPlaceMode), "root_keep", []string{"src"}))
	s.fail("lead", "init plan", mapsWith(a, "moves", []move{{"src", "repos/new"}}))
	write(t, s.file("repos/web/other"), "do not replace")
	s.refused("lead", "init plan", a, "INIT_MOVE_CONFLICT")
	s.ok("lead", "init apply", s.answered(mapsWith(a, "mode", inPlaceMode), Object{"branch:web": "defer"}))
	if !exists(s.file(".git")) || content(t, s.file("repos/web/other")) != "do not replace" {
		t.Fatal("in place failed")
	}
}
