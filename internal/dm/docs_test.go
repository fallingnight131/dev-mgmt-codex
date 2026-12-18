package dm

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestDocsOnDemand(t *testing.T) {
	s := lab(t)
	s.ok("lead", "init plan", nil)
	s.fail("lead", "init apply", Object{})
	if exists(s.file("docs")) {
		t.Fatal("unconfirmed setup created docs")
	}
	s.setup(nil)
	check := func(want ...string) {
		t.Helper()
		entries, err := os.ReadDir(s.file("docs"))
		must(t, err)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if !slices.Equal(names, want) {
			t.Fatalf("docs contains %v, want %v", names, want)
		}
	}
	check("README.md")
	index := content(t, s.file(docIndexPath))
	for _, name := range []string{"requirements", "research", "design", "architecture", "interfaces", "decisions", "testing", "operations", "manuals"} {
		if !strings.Contains(index, name+"/") {
			t.Fatalf("missing category %s", name)
		}
	}
	if !strings.Contains(content(t, s.file("AGENTS.md")), docIndexPath) {
		t.Fatal("missing documentation entry point")
	}
	s.fail("lead", "research write", Object{"topic": "../outside"})
	check("README.md")
	s.ok("lead", "research write", Object{"topic": "标书导出"})
	check("README.md", "research")
	topic := "docs/research/标书导出/"
	if !strings.Contains(content(t, s.file(topic+"调研.md")), "标书导出") || exists(s.file(topic+"assets")) {
		t.Fatal("expected a topic document without empty attachment folders")
	}
	write(t, s.file(docIndexPath), "自定义导航\n")
	write(t, s.file("产品选型.md"), "保留原文\n")
	req := Object{"confirm": true, "moves": []move{{"产品选型.md", "docs/requirements/产品选型.md"}}}
	for range 2 {
		s.ok("lead", "init apply", req)
		check("README.md", "requirements", "research")
		if content(t, s.file(docIndexPath)) != "自定义导航\n" || content(t, s.file("docs/requirements/产品选型.md")) != "保留原文\n" {
			t.Fatal("setup overwrote an edited index or migrated document")
		}
	}
}

func TestDocsExisting(t *testing.T) {
	s := lab(t)
	write(t, s.file("导航.md"), "手写导航\n")
	write(t, s.file("docs/业务/方案.md"), "已有分类\n")
	must(t, os.MkdirAll(s.file("docs/design"), 0700))
	s.ok("lead", "init apply", Object{"confirm": true, "moves": []move{{"导航.md", docIndexPath}}})
	if content(t, s.file(docIndexPath)) != "手写导航\n" || content(t, s.file("docs/业务/方案.md")) != "已有分类\n" || !exists(s.file("docs/design")) {
		t.Fatal("lost migrated index or existing directories")
	}
}

func docsRootFixture(t *testing.T) sandbox {
	t.Helper()
	s := lab(t)
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	write(t, s.file(docIndexPath), "main index\n")
	gitTest(t, s.dir, "add", docIndexPath)
	gitTest(t, s.dir, "commit", "-qm", "docs")
	gitTest(t, s.dir, "switch", "-qc", "feat/unfinished")
	gitTest(t, s.dir, "rm", "-q", docIndexPath)
	gitTest(t, s.dir, "commit", "-qm", "remove on topic")
	return s
}

func TestDocsRootRepository(t *testing.T) {
	s := docsRootFixture(t)
	s.setup(Object{"app": Object{"path": "."}})
	if content(t, s.file(docIndexPath)) != "main index\n" || gitTest(t, s.dir, "status", "--porcelain") != "" {
		t.Fatal("did not preserve primary branch documentation")
	}
	must(t, os.Remove(s.file(docIndexPath)))
	for range 2 {
		must(t, s.workspace("lead").seedDocIndex())
		if exists(s.file(docIndexPath)) {
			t.Fatal("undoing a user's deletion")
		}
		gitTest(t, s.dir, "add", "-u")
	}
}

func TestDocsPendingRoot(t *testing.T) {
	s := docsRootFixture(t)
	write(t, s.file("unfinished.txt"), "in progress")
	pending := s.setup(Object{"app": Object{"path": "."}})
	if pending["state"] != "pending_takeover" || exists(s.file(docIndexPath)) {
		t.Fatal("must leave room for main's index during takeover")
	}
	s.ok("lead", "task adopt", Object{"id": "1", "title": "接管", "repositories": Object{"app": Object{"branch": "feat/unfinished"}}, "confirm": true})
	s.ok("lead", "init apply", Object{"confirm": true})
	if content(t, s.file(docIndexPath)) != "main index\n" || content(t, s.file("worktrees/tasks/1/app/unfinished.txt")) != "in progress" {
		t.Fatal("lost the primary index or the task's changes")
	}
}

func TestDocsRootExclusions(t *testing.T) {
	s := lab(t)
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	w := s.workspace("lead")
	for _, cmd := range []string{"ls-files", "status", "rev-parse"} {
		wantError(t, rejectGit(t, w, 1, cmd).seedDocIndex(), errInterrupted.Error())
	}
	// Keep the real exclude file readable for Git's status checks, then fail
	// specifically when the plugin tries to append its local rule.
	must(t, os.MkdirAll(s.file(".git/blocked/info/exclude"), 0700))
	blocked := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) {
		return []byte(s.file(".git/blocked")), nil
	}, "rev-parse", "--path-format=absolute", "--git-common-dir")
	wantError(t, blocked.seedDocIndex(), "")
	if exists(s.file(docIndexPath)) {
		t.Fatal("created local index without verifying repository and exclusions")
	}
	exclude := s.file(".git/info/exclude")
	write(t, exclude, "# dev-mgmt workspace\n/user-only/\n")
	for range 2 {
		must(t, w.seedDocIndex())
	}
	if rules := content(t, exclude); !strings.Contains(rules, "/user-only/") || strings.Count(rules, "/"+docIndexPath+"\n") != 1 {
		t.Fatal("duplicated or replaced existing exclusions")
	}
	if content(t, s.file(docIndexPath)) != string(docIndex) || gitTest(t, s.dir, "status", "--porcelain") != "" {
		t.Fatal("index missing or dirty root")
	}
}

func TestDocsUntrackedAndNested(t *testing.T) {
	s := lab(t)
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	write(t, s.file(docIndexPath), "untracked\n")
	s.setup(nil)
	if content(t, s.file(docIndexPath)) != "untracked\n" || !strings.Contains(gitTest(t, s.dir, "status", "--porcelain", "-uall"), docIndexPath) {
		t.Fatal("hid or replaced an existing untracked document")
	}
	nested := lab(t)
	gitTest(t, nested.dir, "init", "-q", "-b", "main", "docs")
	nested.setup(nil)
	if exists(nested.file(docIndexPath)) {
		t.Fatal("modified nested repository")
	}
}
