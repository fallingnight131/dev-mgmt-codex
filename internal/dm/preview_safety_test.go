package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewRollback(t *testing.T) {
	s := lab(t)
	setupRepos(s, "api", "web")
	useLegacySelection(s)
	w := s.workspace("ops")
	s.refresh()
	first, e := w.preview()
	must(t, e)
	for _, id := range []string{"api", "web"} {
		changeCommit(t, s.file("repos/"+id), "main.txt", "next-"+id)
	}
	_, e = w.refresh(refreshArgs{Prepare: true})
	must(t, e)
	p, e := w.preview()
	must(t, e)
	v := p.Candidate
	if v == nil || v.ID == first.Current.ID {
		t.Fatal("missing candidate")
	}
	for _, test := range []struct {
		checkpoint string
		n          int
	}{
		{"update-ref", 1}, {"state/previews/", 1}, {"state/preview-transition.yaml", 1},
		{"reset", 2}, {previewFile, 1},
	} {
		t.Run(test.checkpoint, func(t *testing.T) {
			var failed *workspace
			if strings.Contains(test.checkpoint, "/") {
				failed = rejectRecord(t, w, test.checkpoint, test.n)
			} else {
				failed = rejectGit(t, w, test.n, test.checkpoint)
			}
			saved := p
			wantError(t, failed.publish(&saved, v), errInterrupted.Error())
			actual, e := w.preview()
			must(t, e)
			if actual.Current.ID != first.Current.ID || saved.Current.ID != first.Current.ID || actual.Candidate == nil {
				t.Fatal("premature publication")
			}
			for _, id := range []string{"api", "web"} {
				if content(t, s.preview(id, "main.txt")) != "base\n" || gitTest(t, filepath.Dir(s.preview(id, "main.txt")), "rev-parse", "HEAD") != first.Current.Heads[id] {
					t.Fatal("partial preview", id)
				}
			}
		})
	}
	must(t, w.publish(&p, v))
	if p.Current.ID != v.ID || p.Candidate != nil {
		t.Fatal("retry did not commit")
	}
	for _, id := range []string{"api", "web"} {
		if content(t, s.preview(id, "main.txt")) != "next-"+id {
			t.Fatal("wrong retry version", id)
		}
	}
	// Rollback must not reset a tree that the user edited after its switch.
	changed := interceptGit(t, w, 2, func(*exec.Cmd) ([]byte, error) {
		write(t, s.preview("api", "main.txt"), "user edit")
		return nil, errInterrupted
	}, "reset")
	e = changed.publish(&p, first.Current)
	wantError(t, e, "PREVIEW_MODIFIED")
	if content(t, s.preview("api", "main.txt")) != "user edit" || content(t, s.preview("web", "main.txt")) != "next-web" {
		t.Fatal("rollback overwrote new edits")
	}
}
func TestInitialPreviewInterruption(t *testing.T) {
	s := lab(t)
	setupRepos(s, "api", "web")
	w := s.workspace("ops")
	v := fixturePreview(t, s, w, "api", "web")
	p := previewState{}
	failed := rejectGit(t, w, 2, "worktree", "add")
	wantError(t, failed.publish(&p, &v), "保留新建工作树")
	if !exists(s.preview("api", "main.txt")) || exists(s.preview("web", "main.txt")) || p.Current != nil {
		t.Fatal("unsafe partial initialization")
	}
	pins, e := w.pins()
	must(t, e)
	if pins[v.ID] == "" {
		t.Fatal("lost interrupted candidate")
	}
	wantError(t, w.publish(&p, &v), "拒绝接管")
}
func TestPreviewChecks(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	v := fixturePreview(t, s, w, "web")
	wantError(t, w.verifyVersion(nil), "尚未创建")
	for _, id := range []string{"../bad", "unregistered"} {
		_, e := w.transition(id, nil, &v)
		wantError(t, e, "")
	}
	brokenRecord(t, w, identityFile, func() error { _, e := w.transition("web", nil, &v); return e })
	bad := v
	bad.Input.Branch = "HEAD"
	_, e := w.transition("web", nil, &bad)
	wantError(t, e, "分支")
	changed := v
	changed.Input.Branch = "local/other"
	_, e = w.transition("web", &changed, &v)
	wantError(t, e, "别名")
	bad = v
	bad.Heads = map[string]string{"web": "unknown"}
	wantError(t, w.publish(&previewState{}, &bad), "无效的预览提交")
	wantError(t, w.verifyVersion(&bad), "无效的预览提交")
	step, e := w.transition("web", nil, &v)
	must(t, e)
	failed := step
	failed.Original = rejectGit(t, w, 1, "rev-parse", "--quiet").git(step.Original.dir)
	wantError(t, failed.verify(), errInterrupted.Error())
	block := s.file("blocked")
	write(t, block, "user")
	failed = step
	failed.Path = filepath.Join(block, "tree")
	wantError(t, failed.apply(), "")
	must(t, step.apply())
	wantError(t, step.apply(), "拒绝接管")
	same, e := w.transition("web", &v, &v)
	must(t, e)
	must(t, same.apply())
	for _, prefix := range [][]string{{"rev-parse", "--show-toplevel"}, {"rev-parse", "--absolute-git-dir"}, {"rev-parse", "--quiet"}, {"status"}} {
		failed := same
		failed.Original = rejectGit(t, w, 1, prefix...).git(same.Original.dir)
		wantError(t, failed.verify(), errInterrupted.Error())
	}
	for _, in := range []refreshArgs{{Version: "invalid", Tasks: []string{}}, {Version: "missing"}, {Bases: map[string]string{"unknown": "x"}}, {Bases: map[string]string{"web": "missing"}}, {Tasks: []string{"missing"}}} {
		_, e = w.refresh(in)
		wantError(t, e, "")
	}
	must(t, w.save("state/previews/malformed.yaml", version{ID: "malformed"}))
	_, e = w.refresh(refreshArgs{Version: "malformed"})
	wantError(t, e, "不一致")
}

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
