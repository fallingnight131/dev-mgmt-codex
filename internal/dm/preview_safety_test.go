package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotIsolation(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("dev-1")
	p := s.tree("1", "web")
	item := s.task("1")
	s.fail("lead", "task snapshot", Object{"id": "unknown"})
	_, e := w.snapshot(item, "missing", nil)
	wantError(t, e, "未登记")
	brokenRecord(t, w, identityFile, func() error { _, e := w.snapshot(item, "web", nil); return e })
	brokenRecord(t, w, "tasks/1/changes.yaml", func() error { _, e := w.snapshotTask(item); return e })
	partialChanges(t, p)
	originalIndex := gitTest(t, p, "write-tree")
	head := gitTest(t, p, "rev-parse", "HEAD")
	ref := "refs/dev-mgmt/snapshots/1"
	first, e := w.snapshot(item, "web", nil)
	must(t, e)
	if gitTest(t, p, "show", first.Commit+":main.txt") != "working version" {
		t.Fatal("not working copy")
	}
	write(t, filepath.Join(p, "main.txt"), "new content")
	for _, tc := range []struct {
		n      int
		prefix []string
	}{
		{1, []string{"rev-parse", "--absolute-git-dir"}}, {1, []string{"rev-parse", "--quiet"}},
		{1, []string{"rev-parse", head + "^{tree}"}}, {1, []string{"diff"}},
		{1, []string{"ls-files", "--others"}}, {1, []string{"read-tree"}}, {1, []string{"add"}},
		{1, []string{"write-tree"}}, {2, []string{"diff"}}, {2, []string{"rev-parse", "--quiet"}},
		{3, []string{"rev-parse", "--quiet"}}, {1, []string{"show"}}, {1, []string{"commit-tree"}}, {1, []string{"update-ref"}},
	} {
		_, e = rejectGit(t, w, tc.n, tc.prefix...).snapshot(item, "web", nil)
		wantError(t, e, "")
		if gitTest(t, p, "rev-parse", ref) != first.Commit {
			t.Fatal("published broken snapshot", tc)
		}
	}
	fake := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("../outside\x00"), nil }, "ls-files", "--others")
	_, e = fake.snapshot(item, "web", nil)
	wantError(t, e, "相对路径")
	saving := interceptGit(t, w, 1, func(cmd *exec.Cmd) ([]byte, error) {
		b, e := cmd.Output()
		write(t, filepath.Join(p, "main.txt"), "concurrent save")
		return b, e
	}, "write-tree")
	_, e = saving.snapshot(item, "web", nil)
	wantError(t, e, "SNAPSHOT_CHANGED")
	if content(t, filepath.Join(p, "main.txt")) != "concurrent save" || gitTest(t, p, "write-tree") != originalIndex || gitTest(t, p, "rev-parse", ref) != first.Commit {
		t.Fatal("racy snapshot published or edit lost")
	}
	write(t, filepath.Join(p, "main.txt"), sampleAssignment+"invalid-placeholder")
	_, e = w.snapshotTask(item)
	wantError(t, e, "敏感")
	must(t, os.Remove(filepath.Join(p, "main.txt")))
	snap, e := w.snapshot(item, "web", nil)
	must(t, e)
	if strings.Contains(gitTest(t, p, "ls-tree", "--name-only", snap.Commit), "main.txt") || gitTest(t, p, "show", ":main.txt") != "index version" {
		t.Fatal("working deletion mixed with index")
	}
}
func TestUnbornSnapshotFailure(t *testing.T) {
	s := lab(t)
	p := s.file("repos/empty")
	must(t, os.MkdirAll(p, 0700))
	gitTest(t, p, "init", "-q", "-b", "main")
	s.setup(Object{"empty": Object{"path": "repos/empty"}})
	s.create("1", "empty")
	w := s.workspace("dev-1")
	item := s.task("1")
	for _, cmd := range []string{"mktree", "commit-tree"} {
		_, e := rejectGit(t, w, 1, cmd).snapshot(item, "empty", nil)
		wantError(t, e, errInterrupted.Error())
	}
	if gitTest(t, p, "for-each-ref", "refs/heads") != "" {
		t.Fatal("created a formal branch during preview")
	}
}

func TestFixedPreviewTransitionProtection(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	v := fixturePreview(t, s, w, "web")
	head := v.Heads["web"]
	repo := s.file("repos/web")
	path := s.file("worktrees/preview/web")
	old := transition{ID: "web", Path: path, Original: w.git(repo), Before: head, After: head, Branch: v.Input.Branch}
	wantError(t, (transition{}).apply(), "无效")
	wantError(t, old.apply(), "")
	gitTest(t, repo, "worktree", "add", "-b", v.Input.Branch, path, head)
	must(t, old.apply())
	must(t, w.verifyVersion(&v))
	wantError(t, w.verifyVersion(nil), "旧预览")
	bad := v
	bad.Input.Branch = "../escape"
	bad.ID = "preview-" + fingerprint(bad.Input)[:24]
	wantError(t, w.verifyVersion(&bad), "路径或分支")
	bad.Heads = map[string]string{"lost": head}
	wantError(t, w.verifyVersion(&bad), "")
	old.After = changeCommit(t, repo, "main.txt", "updated")
	wantError(t, old.apply(), "仅可切换")
	for _, prefix := range [][]string{{"rev-parse", "--absolute-git-dir"}, {"rev-parse", "--quiet"}, {"status"}} {
		failed := old
		failed.Original = rejectGit(t, w, 1, prefix...).git(repo)
		wantError(t, failed.apply(), errInterrupted.Error())
	}
	if gitTest(t, path, "rev-parse", "HEAD") != head || gitTest(t, path, "branch", "--show-current") != v.Input.Branch {
		t.Fatal("touched the historic branch")
	}
}

func TestPreviewReceiptProtection(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	w := s.workspace("ops")
	old := fixturePreview(t, s, w, "web", "api")
	name := "state/previews/" + old.ID + ".yaml"
	t.Run("broken", func(t *testing.T) {
		corruptRecord(t, w, name)
		_, _, e := w.compose(old.Input)
		wantError(t, e, "配置")
	})
	t.Run("mismatch", func(t *testing.T) {
		bad := old
		bad.ID = "wrong"
		must(t, w.save(name, bad))
		_, _, e := w.compose(old.Input)
		wantError(t, e, "不符")
		must(t, w.save(name, old))
	})
	_, _, e := rejectGit(t, w, 1, "rev-parse", "--quiet").compose(old.Input)
	wantError(t, e, errInterrupted.Error())
	input := old.Input
	input.Branch = "instance-fixed"
	brokenRecord(t, w, identityFile, func() error { _, _, err := w.compose(input); return err })
	_, _, e = w.compose(composition{Bases: map[string]target{"missing": {}}})
	wantError(t, e, "")
	ref := "refs/dev-mgmt/previews/preview-" + fingerprint(input)[:24]
	assertNoRefs := func() {
		t.Helper()
		for _, id := range []string{"api", "web"} {
			if got := gitTest(t, s.file("repos/"+id), "for-each-ref", ref); got != "" {
				t.Fatal("unpublished reference", id, got)
			}
		}
	}
	_, _, e = rejectGit(t, w, 2, "update-ref").compose(input)
	wantError(t, e, errInterrupted.Error())
	assertNoRefs()
	_, _, e = rejectRecord(t, w, "state/previews/", 1).compose(input)
	wantError(t, e, errInterrupted.Error())
	assertNoRefs()
	web := s.file("repos/web")
	other := changeCommit(t, web, "main.txt", "new head")
	gitTest(t, web, "update-ref", ref, other)
	_, _, e = w.compose(input)
	wantError(t, e, "")
	if gitTest(t, web, "rev-parse", ref) != other || gitTest(t, s.file("repos/api"), "for-each-ref", ref) != "" {
		t.Fatal("overwrote concurrent ref")
	}
}

func TestPreviewMergeFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	repo := s.file("repos/web")
	base := gitTest(t, repo, "rev-parse", "HEAD")
	tip := changeCommit(t, repo, "other", "change")
	c := composition{Branch: "instance-fixed", Bases: map[string]target{"web": {Base: "main", SHA: base}}, Tasks: []inputTask{{ID: "task", Repos: map[string]snapshot{"web": {Commit: tip}}}}}
	for _, prefix := range [][]string{{"rev-parse", "--quiet"}, {"commit-tree"}} {
		_, _, e := rejectGit(t, w, 1, prefix...).compose(c)
		wantError(t, e, errInterrupted.Error())
	}
	if gitTest(t, repo, "for-each-ref", "refs/dev-mgmt/previews/") != "" {
		t.Fatal("retained an incomplete version")
	}
}

func TestUnbornCombination(t *testing.T) {
	s := lab(t)
	p := s.file("repos/empty")
	must(t, os.MkdirAll(p, 0700))
	gitTest(t, p, "init", "-q", "-b", "main")
	s.setup(Object{"empty": Object{"path": "repos/empty"}})
	for _, id := range []string{"1", "2"} {
		s.create(id, "empty")
		write(t, filepath.Join(s.tree(id, "empty"), id+".txt"), id)
	}
	s.files("empty", "1", "2")
	if gitTest(t, p, "branch", "--show-current") != "main" || gitTest(t, p, "branch", "--list", "main") != "" {
		t.Fatal("preview wrote to primary")
	}
	if content(t, s.preview("empty", "1.txt")) != "1" || content(t, s.preview("empty", "2.txt")) != "2" || exists(s.file("worktrees/preview")) {
		t.Fatal("bad first preview")
	}
}

func TestInterruptedPreviewPublication(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	w := s.workspace("ops")
	targets := []runTarget{{ID: "sample", FilesOnly: []string{"web", "api"}, Source: runSource{Kind: "baseline"}}}
	input := composition{Branch: "instance-fixed", Bases: map[string]target{}, Tasks: []inputTask{}}
	for _, id := range targets[0].FilesOnly {
		input.Bases[id] = target{"main", gitTest(t, s.file("repos/"+id), "rev-parse", "HEAD")}
	}
	id := "preview-" + fingerprint(input)[:24]
	name := "state/previews/" + id + ".yaml"
	ref := "refs/dev-mgmt/previews/" + id
	s.interrupt("ops", "ops plan", Object{"targets": targets}, name, 2)
	var draft version
	must(t, w.read(name, &draft))
	if draft.Preparing == "" || s.ok("ops", "preview prune", nil)["protected"].(Object)[id] == nil {
		t.Fatal("missing draft")
	}
	_, e := w.savedSource(runSource{Kind: "saved", Version: id}, map[string]bool{"web": true})
	wantError(t, e, "不可用")
	damaged := draft
	damaged.Created = "changed"
	must(t, w.save(name, damaged))
	_, _, e = w.compose(input)
	wantError(t, e, "准备记录")
	must(t, w.save(name, draft))
	web := s.file("repos/web")
	gitTest(t, web, "update-ref", "-d", ref, draft.Heads["web"])
	_, _, e = rejectGit(t, w, 1, "rev-parse", "--quiet").compose(input)
	wantError(t, e, errInterrupted.Error())
	_, _, e = rejectRecord(t, w, name, 1).compose(input)
	wantError(t, e, errInterrupted.Error())
	if gitTest(t, web, "for-each-ref", ref) != "" || gitTest(t, s.file("repos/api"), "rev-parse", ref) != draft.Heads["api"] {
		t.Fatal("partial resume discarded earlier work")
	}
	s.ok("ops", "ops plan", Object{"targets": targets})
	ready, e := w.savedSource(runSource{Kind: "saved", Version: id}, map[string]bool{"web": true})
	must(t, e)
	if ready.Preparing != "" || ready.Created != draft.Created || gitTest(t, web, "rev-parse", ref) != draft.Heads["web"] {
		t.Fatal("regenerated interrupted version")
	}
}
