package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectRefusesUncertainInput(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	p := s.repo("app", "main")
	g := w.git(p)
	name := recoveryName("1", "app")
	brokenRecord(t, w, name, func() error { _, e := w.protect(g, "1", "app", "sync"); return e })
	saved, e := w.protect(g, "1", "app", "sync")
	must(t, e)
	must(t, w.restore(g, "1", "app", saved, true))
	if saved.Stash != "" || exists(s.file(meta+"/"+name)) {
		t.Fatal("clean checkout created recovery state")
	}
	write(t, filepath.Join(p, "main.txt"), sampleAssignment+"placeholder-value")
	_, e = w.protect(g, "1", "app", "sync")
	wantError(t, e, "脱敏")
	write(t, filepath.Join(p, "main.txt"), "work\n")
	for file, body := range map[string]string{".env.local": "scratch", "credentials.txt": sampleAssignment + "sensitive-placeholder"} {
		path := filepath.Join(p, file)
		write(t, path, body)
		_, e = g.changes()
		wantError(t, e, "敏感")
		if content(t, path) != body {
			t.Fatal("modified excluded input")
		}
		must(t, os.Remove(path))
	}
	must(t, os.Remove(filepath.Join(p, "main.txt")))
	_, e = g.changes()
	must(t, e)
	for _, tc := range []struct {
		n    int
		args []string
	}{
		{1, []string{"rev-parse", "--absolute-git-dir"}}, {1, []string{"rev-parse", "--quiet"}}, {1, []string{"symbolic-ref"}},
		{1, []string{"diff"}}, {2, []string{"diff"}}, {3, []string{"diff"}}, {4, []string{"diff"}}, {5, []string{"diff"}},
		{1, []string{"ls-files", "--others"}}, {2, []string{"ls-files", "--others"}},
	} {
		v := rejectGit(t, w, tc.n, tc.args...)
		_, e = v.protect(v.git(p), "1", "app", "sync")
		wantError(t, e, errInterrupted.Error())
	}
	_, e = rejectRecord(t, w, name, 1).protect(g, "1", "app", "sync")
	wantError(t, e, errInterrupted.Error())
	if exists(filepath.Join(p, "main.txt")) || gitTest(t, p, "stash", "list") != "" {
		t.Fatal("touched checkout on refused protection")
	}
	for _, name := range []string{"../outside", "missing"} {
		fake := func(*exec.Cmd) ([]byte, error) { return []byte(name + "\x00"), nil }
		_, e := interceptGit(t, w, 1, fake, "ls-files", "--others").git(p).boundary()
		wantError(t, e, "")
		if name == "../outside" {
			_, e = interceptGit(t, w, 1, fake, "ls-files", "--others").git(p).changes()
			wantError(t, e, "相对路径")
		}
	}
}
func TestProtectInterruptions(t *testing.T) {
	for _, tc := range []struct {
		id, cmd string
		n       int
	}{
		{"preflight", "rev-parse", 2}, {"after-stash", "rev-parse", 3},
		{"message", "log", 1}, {"pin", "update-ref", 1}, {"status", "status", 2}, {"journal", "", 2},
	} {
		t.Run(tc.id, func(t *testing.T) {
			s := lab(t)
			p := s.repo("web", "main")
			w := s.workspace("lead")
			write(t, filepath.Join(p, "main.txt"), "never lose this")
			name := recoveryName("1", "web")
			v := w
			if tc.cmd == "" {
				v = rejectRecord(t, w, name, tc.n)
			} else if tc.cmd == "rev-parse" {
				v = rejectGit(t, w, tc.n, "rev-parse", "--quiet")
			} else {
				v = rejectGit(t, w, tc.n, tc.cmd)
			}
			_, e := v.protect(v.git(p), "1", "web", "sync")
			wantError(t, e, "")
			var checkpoint recovery
			must(t, w.read(name, &checkpoint))
			if checkpoint.Marker == "" {
				t.Fatal("missing recovery key")
			}
			if tc.id == "preflight" {
				if content(t, filepath.Join(p, "main.txt")) != "never lose this" || gitTest(t, p, "stash", "list") != "" {
					t.Fatal("unexpected stash")
				}
				return
			}
			id, e := w.git(p).pendingStash(checkpoint)
			must(t, e)
			if !objectID(id) || gitTest(t, p, "show", id+":main.txt") != "never lose this" {
				t.Fatal("unrecoverable saved data")
			}
			if checkpoint.Stash != "" && checkpoint.Stash != id {
				t.Fatal("wrong stash pinned")
			}
		})
	}
}
func TestRootProtection(t *testing.T) {
	s := lab(t)
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	w := s.workspace("lead")
	g := w.git(s.dir)
	write(t, s.file("file"), "original")
	_, e := w.protect(g, "1", "web", "adopt")
	wantError(t, e, "无初始提交")
	gitTest(t, s.dir, "add", "file")
	gitTest(t, s.dir, "commit", "-qm", "base")
	write(t, s.file("file"), "unfinished")
	_, e = w.protect(g, "1", "web", "adopt")
	wantError(t, e, "管理目录")
	write(t, s.file(".git/info/exclude"), "/.dev-mgmt/\n/artifacts/\n/worktrees/\n")
	write(t, s.file("AGENTS.md"), "custom")
	_, e = w.protect(g, "1", "web", "adopt")
	wantError(t, e, "嵌套")
	write(t, s.file(meta+"/tracked"), "must stay")
	gitTest(t, s.dir, "add", "-f", meta+"/tracked")
	_, e = w.protect(g, "1", "web", "adopt")
	wantError(t, e, "已跟踪")
	if content(t, s.file("file")) != "unfinished" || content(t, s.file(meta+"/tracked")) != "must stay" || gitTest(t, s.dir, "stash", "list") != "" {
		t.Fatal("changed unsafe root")
	}
}
func TestIgnoredOverlaps(t *testing.T) {
	s := lab(t)
	p := s.repo("app", "main")
	w := s.workspace("lead")
	g := w.git(p)
	gitTest(t, p, "switch", "-c", "upstream")
	write(t, filepath.Join(p, "dir.ignored"), "tracked file")
	write(t, filepath.Join(p, "file.ignored/child"), "tracked child")
	gitTest(t, p, "add", "-f", "dir.ignored", "file.ignored/child")
	gitTest(t, p, "commit", "-qm", "conflict")
	gitTest(t, p, "switch", "main")
	write(t, filepath.Join(p, "dir.ignored/child"), "user")
	wantError(t, g.overlap("upstream"), "本机目录")
	must(t, os.Rename(filepath.Join(p, "dir.ignored"), filepath.Join(p, "other.ignored")))
	write(t, filepath.Join(p, "file.ignored"), "user2")
	wantError(t, g.overlap("upstream"), "本机文件")
	for _, cmd := range []string{"diff", "ls-files"} {
		wantError(t, rejectGit(t, w, 1, cmd).git(p).overlap("upstream"), errInterrupted.Error())
	}
	if content(t, filepath.Join(p, "file.ignored")) != "user2" || content(t, filepath.Join(p, "other.ignored/child")) != "user" {
		t.Fatal("changed ignored files")
	}
}
func TestTakeoverRefusals(t *testing.T) {
	s := lab(t)
	p := s.repo("app", "main")
	w := s.workspace("lead")
	tr := &taskRepo{Branch: "feature"}
	item := task{ID: "1", Repos: map[string]*taskRepo{"app": tr}}
	r := repository{Path: "repos/app", Primary: "main"}
	dir := s.tree("1", "app")
	attempt := func(v *workspace) error { return v.takeover(item, "app", v.git(p), r, dir) }
	brokenRecord(t, w, recoveryName("1", "app"), func() error { return attempt(w) })
	wantError(t, attempt(w), "提交身份")
	s.setup(Object{"app": Object{"path": "repos/app"}})
	for _, tc := range [][]string{{"symbolic-ref"}, {"rev-parse", "--quiet"}, {"var"}, {"worktree", "add"}} {
		wantError(t, attempt(rejectGit(t, w, 1, tc...)), errInterrupted.Error())
	}
	write(t, filepath.Join(p, ".env"), "keep")
	wantError(t, attempt(w), "敏感")
	must(t, os.Remove(filepath.Join(p, ".env")))
	gitTest(t, p, "switch", "-c", "unrelated")
	wantError(t, attempt(w), "不存在")
	gitTest(t, p, "switch", "main")
	wantError(t, attempt(rejectGit(t, w, 1, "rev-parse", "--show-toplevel")), errInterrupted.Error())
	must(t, attempt(w))
	if gitTest(t, dir, "branch", "--show-current") != tr.Branch {
		t.Fatal("wrong branch")
	}
	empty := s.file("empty")
	must(t, os.MkdirAll(empty, 0700))
	gitTest(t, empty, "init", "-q", "-b", "main")
	wantError(t, w.takeover(item, "app", at(empty), r, s.tree("2", "app")), "没有原提交")
}
func TestTakeoverRestoreFailure(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "main")
	partialChanges(t, p)
	s.setup(Object{"web": Object{"path": "repos/web"}})
	w := s.workspace("lead")
	v := rejectGit(t, w, 1, "stash", "apply")
	_, e := adoptTask(v, createTaskArgs{ID: "1", Title: "暂存", Confirm: true, Repos: map[string]repoRequest{"web": {Branch: "wip", AdoptHead: gitTest(t, p, "rev-parse", "HEAD")}}})
	wantError(t, e, "恢复冲突")
	var saved recovery
	must(t, w.read(recoveryName("1", "web"), &saved))
	if !strings.HasPrefix(saved.Marker, "dev-mgmt-") || saved.Phase != "saved" {
		t.Fatal("missing durable checkpoint")
	}
	_, e = recoverTask(w, recoverArgs{ID: "1", Repo: "web", Confirm: true, Object: saved.Stash})
	must(t, e)
	s.ok("lead", "task repair", Object{"id": "1", "confirm": true})
	verifyChanges(t, s.tree("1", "web"))
}
