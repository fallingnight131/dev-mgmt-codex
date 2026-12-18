package dm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitRulesSafety(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "AGENTS.md"), "outside")
	linkDir(t, outside, s.file("link"))
	must(t, os.MkdirAll(s.file("folder.md"), 0700))
	for _, name := range []string{"link/AGENTS.md", "../outside.md", "no.md", "folder.md", ".env", "refs\\rules.md", meta + "/secret.md"} {
		s.fail("lead", "init plan", Object{"mode": inPlaceMode, "rules": []string{name}})
	}
	if exists(s.file(meta)) || content(t, filepath.Join(outside, "AGENTS.md")) != "outside" {
		t.Fatal("unsafe discovery")
	}
	before, e := w.conventionStatus()
	must(t, e)
	if before["indexed"] != false {
		t.Fatal("legacy workspace")
	}
	if e = w.saveConventions(conventionIndex{Extra: []string{"link/AGENTS.md"}}, nil); e == nil {
		t.Fatal("followed link")
	}
	missing := *w
	missing.Root = s.file("missing")
	_, e = missing.guideSources(nil)
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	wantError(t, missing.seedInstructions(), "")
	for _, name := range []string{"AGENTS.override.md", "agents.md"} {
		v := lab(t)
		write(t, v.file(name), "local rules\n")
		v.initProject(nil)
		if content(t, v.file(name)) != "local rules\n" {
			t.Fatal("rewrote instructions")
		}
		if name == "AGENTS.override.md" && exists(v.file("AGENTS.md")) {
			t.Fatal("added competing guidance")
		}
	}
	s.initProject(nil)
	brokenRecord(t, w, conventionsFile, func() error {
		_, e := w.reviewInit(initArgs{})
		if e == nil {
			t.Fatal("ignored corrupt index")
		}
		_, e = status(w, empty{})
		return e
	})
	must(t, w.save(conventionsFile, conventionIndex{Mode: organizeMode, Extra: []string{"link/AGENTS.md"}}))
	_, e = w.conventionStatus()
	wantError(t, e, "链接")
}

func TestInitChoiceSafety(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	base := initQuestion{ID: "one", Subject: "scope", Options: []string{"a", "b"}}
	for _, q := range []initQuestion{
		{ID: "branch:web", Subject: "x", Options: base.Options},
		{ID: "empty", Subject: "  ", Options: base.Options},
		{ID: "bad", Subject: "api_key=" + strings.Repeat("x", 10), Options: base.Options},
		{ID: "empty", Subject: "x", Options: []string{" ", "b"}},
		{ID: "dupe", Subject: "x", Options: []string{"same", "same"}},
		{ID: "bad", Subject: "x", Options: base.Options, Repo: "missing"},
	} {
		_, e := w.reviewInit(initArgs{Mode: freshMode, Conflicts: []initQuestion{q}})
		wantError(t, e, "")
	}
	s.fail("lead", "init plan", Object{"mode": freshMode, "conflicts": []initQuestion{base, base}})
	p := initReview{Catalog: catalog{Repos: map[string]repository{"web": {}}}}
	for _, name := range []string{"commit.require_body", "git.sync_strategy", "commit.format", "secrets.enabled", "commit.language", "base", "delivery.target_branch"} {
		q := initQuestion{ID: "override", Repo: "web", Subject: "rule", Setting: name, Options: []string{"--invalid", "x"}}
		p.Questions = []initQuestion{q}
		wantError(t, p.validateQuestions(), "不支持")
	}
	q := initQuestion{ID: "m", Repo: "web", Subject: "strategy", Setting: "git.sync_strategy", Options: []string{"merge", "rebase"}}
	other := q
	other.ID = "other"
	p.Questions = []initQuestion{q, other}
	wantError(t, p.validateQuestions(), "合并")
	must(t, p.resolve(w, q, "merge"))
	if p.Catalog.Repos["web"].Overrides["git"]["sync_strategy"] != "merge" {
		t.Fatal("missing nested setting")
	}
	s.repo("web", "main")
	in := Object{"mode": inPlaceMode, "catalog": catalog{Repos: map[string]repository{"web": {Path: "repos/web"}}}}
	q.Setting = "base"
	q.Options = []string{"main", "bad..name"}
	in["conflicts"] = []initQuestion{q}
	bad := s.answered(in, Object{"m": "bad..name"})
	s.fail("lead", "init apply", bad)
	if exists(s.file(meta)) {
		t.Fatal("invalid answer mutated workspace")
	}
	delete(in, "conflicts")
	in["catalog"] = catalog{Repos: map[string]repository{"web": {Path: "repos/web", Overrides: map[string]map[string]any{"git": {"sync_strategy": "merge"}}}}}
	a := s.answered(in, Object{"setting:web:git.sync_strategy": "merge"})
	s.ok("lead", "init apply", a)
	if len(s.ok("lead", "init plan", in)["conflicts"].([]any)) != 0 {
		t.Fatal("repeated resolved setting")
	}
	v := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("# invalid\n"), nil }, "status")
	_, e := reviewBranch(v.git(s.file("repos/web")))
	wantError(t, e, "无法确认")
}

func TestInitReviewMoveList(t *testing.T) {
	s := lab(t)
	write(t, s.file("note.md"), "one")
	write(t, s.file("blocked.md"), "two")
	write(t, s.file("docs/blocked.md"), "existing")
	first := move{"note.md", "docs/note.md"}
	for _, m := range []move{{"note.md", "../escape"}, {"blocked.md", "unmanaged/name"}, {"blocked.md", "docs/note.md"}, {"blocked.md", "docs/blocked.md"}, {"AGENTS.md", "docs/rules.md"}, {".workspace", "docs/w"}, {"blocked.md", "docs/note.md/sub"}} {
		proposal := Object{"mode": organizeMode, "moves": []move{first, m}}
		s.fail("lead", "init plan", proposal)
		s.fail("lead", "init apply", mapsWith(proposal, "confirm", true))
		if !exists(s.file("note.md")) || exists(s.file("docs/note.md")) || exists(s.file(meta)) {
			t.Fatal("moved a file before checking the whole list")
		}
	}
	before := s.repo("raw", "main")
	write(t, filepath.Join(before, "AGENTS.md"), "team\n")
	gitTest(t, before, "add", "AGENTS.md")
	gitTest(t, before, "commit", "-qm", "standards")
	must(t, os.Rename(before, s.file("raw")))
	in := Object{"mode": organizeMode, "moves": []move{{"raw", "repos/app"}, first},
		"catalog":   catalog{Repos: map[string]repository{"app": {Path: "repos/app"}}},
		"rules":     []string{"note.md"},
		"conflicts": []initQuestion{{ID: "check", Subject: "check", Sources: []string{"raw/AGENTS.md", "note.md"}, Options: []string{"test", "lint"}}}}
	s.ok("lead", "init apply", s.answered(in, Object{"check": "test"}))
	c, e := s.workspace("lead").conventions()
	must(t, e)
	if c.Sources["repos/app/AGENTS.md"] != digest([]byte("team\n")) || c.Sources["docs/note.md"] != digest([]byte("one")) || c.Decisions["check"].Question.Sources[0] != "repos/app/AGENTS.md" {
		t.Fatal(c)
	}
	if len(s.ok("lead", "init plan", nil)["conflicts"].([]any)) > 0 {
		t.Fatal("unexpected conflict")
	}
}

func TestInitFailureRecovery(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	write(t, s.file("AGENTS.md"), "unaltered")
	a := initArgs{Mode: organizeMode, Confirm: true}
	_, e := attemptInit(rejectRecord(t, w, conventionsFile, 1), a)
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	s.fail("lead", "init plan", Object{"mode": inPlaceMode})
	if content(t, s.file("AGENTS.md")) != "unaltered" {
		t.Fatal("failed write changed user rules")
	}
	s.initProject(nil)
	if !exists(s.file(meta + "/" + conventionsFile)) {
		t.Fatal("no recovery")
	}
	brokenRecord(t, w, journalFile, func() error { _, err := w.applyReviewedInit(a, initReview{}); return err })
	brokenRecord(t, w, "workspace.yaml", func() error { _, err := w.applyReviewedInit(a, initReview{}); return err })
	t.Run("preflight moved since plan", func(t *testing.T) {
		s := lab(t)
		w := s.workspace("lead")
		write(t, s.file("readme.txt"), "unmoved")
		a := initArgs{Mode: organizeMode, Moves: []move{{"readme.txt", "docs/notes.txt"}}}
		p, e := w.reviewInit(a)
		must(t, e)
		write(t, s.file("docs/notes.txt"), "new")
		_, e = w.applyReviewedInit(a, p)
		wantError(t, e, "目标存在")
		if content(t, s.file("readme.txt")) != "unmoved" || content(t, s.file("docs/notes.txt")) != "new" {
			t.Fatal("overwrite")
		}
	})
	t.Run("git rule exclusion", func(t *testing.T) {
		s := lab(t)
		gitTest(t, s.dir, "init", "-qb", "main")
		w := s.workspace("lead")
		wantError(t, rejectGit(t, w, 1, "rev-parse").seedInstructions(), errInterrupted.Error())
		must(t, os.MkdirAll(s.file(".git/fake/info/exclude"), 0700))
		v := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte(s.file(".git/fake")), nil }, "rev-parse")
		wantError(t, v.seedInstructions(), "")
		if exists(s.file("AGENTS.md")) {
			t.Fatal("wrote a file after exclusion failed")
		}
	})
	t.Run("switch after drift", func(t *testing.T) {
		s := lab(t)
		root := s.repo("web", "main")
		gitTest(t, root, "switch", "-qc", "topic")
		w := s.workspace("lead")
		a := initArgs{Mode: inPlaceMode, Catalog: catalog{Repos: map[string]repository{"web": {Path: "repos/web"}}}, Answers: map[string]string{"branch:web": "switch_primary"}}
		p, e := w.reviewInit(a)
		must(t, e)
		for _, tc := range []struct {
			n   int
			cmd string
		}{{3, "rev-parse"}, {1, "status"}, {1, "symbolic-ref"}, {2, "status"}} {
			_, e = rejectGit(t, w, tc.n, tc.cmd).applyReviewedInit(a, p)
			wantError(t, e, errInterrupted.Error())
			if gitTest(t, root, "branch", "--show-current") != "topic" {
				t.Fatal("switched despite failed validation")
			}
		}
		gitTest(t, root, "commit", "--allow-empty", "-qm", "changed")
		_, e = w.applyReviewedInit(a, p)
		if e == nil || !strings.Contains(e.Error(), "STALE_PLAN") || gitTest(t, root, "branch", "--show-current") != "topic" {
			t.Fatal("branch guard", e)
		}
	})
}
