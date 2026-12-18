package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func partialChanges(t *testing.T, root string) {
	t.Helper()
	write(t, filepath.Join(root, "main.txt"), "index version\n")
	gitTest(t, root, "add", "main.txt")
	write(t, filepath.Join(root, "main.txt"), "working version\n")
	write(t, filepath.Join(root, "added 中文.txt"), "untracked")
	write(t, filepath.Join(root, "machine.ignored"), "private")
}
func verifyChanges(t *testing.T, root string) {
	t.Helper()
	if gitTest(t, root, "show", ":main.txt") != "index version" || content(t, filepath.Join(root, "main.txt")) != "working version\n" || content(t, filepath.Join(root, "added 中文.txt")) != "untracked" {
		t.Fatal("lost staged, unstaged or untracked data")
	}
}
func TestInterruptedAdoption(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "main")
	gitTest(t, p, "switch", "-c", "topic")
	partialChanges(t, p)
	s.setup(Object{"web": Object{"path": "repos/web"}})
	input := Object{"id": "1", "title": "接管", "repositories": Object{"web": Object{"branch": "topic"}}, "confirm": true}
	name := recoveryName("1", "web")
	s.interrupt("lead", "task adopt", input, name, 2)
	w := s.workspace("lead")
	var rec recovery
	must(t, w.read(name, &rec))
	if rec.Stash != "" || rec.Phase != "saving" || rec.Marker == "" {
		t.Fatal("interrupted between wrong checkpoints")
	}
	expected := gitTest(t, p, "rev-parse", "refs/stash")
	write(t, filepath.Join(p, "main.txt"), "a different manual stash")
	gitTest(t, p, "stash", "push", "-m", "user save")
	other := gitTest(t, p, "rev-parse", "refs/stash")
	args := Object{"id": "1", "repo": "web", "object": other, "confirm": true}
	s.refused("lead", "task repair", Object{"id": "1", "confirm": true}, "接管曾中断")
	s.refused("lead", "task recover", args, "不匹配")
	if got := s.ok("lead", "task recovery", Object{"id": "1"})["web"].(Object)["stash"]; got != expected {
		t.Fatalf("resolved %v, expected %s", got, expected)
	}
	args["object"] = expected
	gitTest(t, p, "switch", "main")
	s.refused("lead", "task recover", args, "已变化")
	s.refused("lead", "task recovery", Object{"id": "1"}, "已变化")
	gitTest(t, p, "switch", "topic")
	s.ok("lead", "task recover", args)
	verifyChanges(t, p)
	if gitTest(t, p, "rev-parse", "refs/stash") != other || gitTest(t, p, "show", "refs/stash:main.txt") != "a different manual stash" {
		t.Fatal("touched the newer stash")
	}
	s.fail("lead", "task recover", args)
	s.ok("lead", "task repair", Object{"id": "1", "confirm": true})
	verifyChanges(t, s.tree("1", "web"))
	if gitTest(t, p, "branch", "--show-current") != "main" || content(t, filepath.Join(p, "machine.ignored")) != "private" || gitTest(t, p, "rev-parse", "refs/stash") != other {
		t.Fatal("retry changed unrelated state")
	}
}

func TestRecoveryAuthorization(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	p := s.tree("1", "web")
	g := w.git(p)
	name := recoveryName("1", "web")
	in := recoverArgs{ID: "1", Repo: "web", Confirm: true}
	_, e := recoverTask(w, recoverArgs{})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	_, e = recoverTask(w, recoverArgs{ID: "missing", Confirm: true})
	wantError(t, e, "")
	_, e = recoverTask(s.workspace("ops"), in)
	wantError(t, e, "")
	_, e = recoverTask(w, recoverArgs{ID: "1", Repo: "absent", Confirm: true})
	wantError(t, e, "未登记")
	_, e = recoverTask(w, in)
	wantError(t, e, "")
	s.fail("lead", "task recovery", Object{"id": "none"})
	if len(s.ok("lead", "task recovery", Object{"id": "1"})) != 0 {
		t.Fatal("invented recovery")
	}
	brokenRecord(t, w, name, func() error { _, e := recoveryStatus(w, byID{"1"}); return e })
	partialChanges(t, p)
	v := rejectGit(t, w, 1, "stash", "push")
	_, e = v.protect(v.git(p), "1", "web", "sync")
	wantError(t, e, errInterrupted.Error())
	verifyChanges(t, p)
	_, e = recoverTask(w, in)
	wantError(t, e, "未发现匹配")
	in.Verified = "已核查原提交及暂存区"
	write(t, filepath.Join(p, "main.txt"), "different")
	_, e = recoverTask(w, in)
	wantError(t, e, "未发现匹配")
	write(t, filepath.Join(p, "main.txt"), "working version\n")
	_, e = recoverTask(w, in)
	must(t, e)
	saved, e := w.protect(g, "1", "web", "sync")
	must(t, e)
	if !objectID(saved.Stash) {
		t.Fatal("no object")
	}
	_, e = w.protect(g, "1", "web", "sync")
	wantError(t, e, "仍有未恢复")
	in.Object = saved.Stash
	in.Verified = sampleAssignment + "fixture-credential"
	_, e = recoverTask(w, in)
	wantError(t, e, "脱敏")
	in.Verified = ""
	for _, cmd := range [][]string{{"rev-parse", "--absolute-git-dir"}, {"stash", "apply"}} {
		_, e = recoverTask(rejectGit(t, w, 1, cmd...), in)
		wantError(t, e, errInterrupted.Error())
	}
	write(t, filepath.Join(p, "extra"), "user")
	_, e = recoverTask(w, in)
	wantError(t, e, "工作树非空")
	must(t, os.Remove(filepath.Join(p, "extra")))
	ref := "refs/dev-mgmt/recovery/1/web"
	gitTest(t, p, "update-ref", ref, saved.Head)
	_, e = recoverTask(w, in)
	wantError(t, e, "恢复引用已变化")
	gitTest(t, p, "update-ref", "-d", ref, saved.Head)
	_, e = recoverTask(rejectGit(t, w, 1, "update-ref"), in)
	wantError(t, e, errInterrupted.Error())
	_, e = recoverTask(rejectRecord(t, w, name, 1), in)
	wantError(t, e, errInterrupted.Error())
	if gitTest(t, p, "rev-parse", ref) != saved.Stash {
		t.Fatal("missing recovery object")
	}
	bad := saved
	bad.Stash = strings.Repeat("0", 40)
	must(t, w.save(name, bad))
	badIn := in
	badIn.Object = bad.Stash
	_, e = recoverTask(w, badIn)
	wantError(t, e, "不可用")
	must(t, w.save(name, saved))
	_, e = recoverTask(w, in)
	must(t, e)
	verifyChanges(t, p)
	if gitTest(t, p, "for-each-ref", ref) != "" {
		t.Fatal("completed recovery still pinned")
	}
}
func TestRecoveryClaims(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "main")
	w := s.workspace("lead")
	g := w.git(p)
	_, e := g.pendingStash(recovery{})
	wantError(t, e, "标记")
	r := recovery{Head: gitTest(t, p, "rev-parse", "HEAD"), Marker: "dev-mgmt-" + token()}
	_, e = rejectGit(t, w, 1, "stash", "list").git(p).pendingStash(r)
	wantError(t, e, errInterrupted.Error())
	for _, text := range []string{"first", "second"} {
		write(t, filepath.Join(p, "main.txt"), text)
		gitTest(t, p, "stash", "push", "-m", r.Marker)
	}
	_, e = g.pendingStash(r)
	wantError(t, e, "不唯一")
	if n := strings.Count(gitTest(t, p, "stash", "list"), r.Marker); n != 2 {
		t.Fatal("changed ambiguous stashes")
	}
}

func TestRestorationBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, msg string }{
		{"content", "暂存边界或文件变化"}, {"index", "暂存边界或增量变化"},
		{"write", errInterrupted.Error()}, {"drop", errInterrupted.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := lab(t)
			p := s.repo("web", "main")
			w := s.workspace("lead")
			partialChanges(t, p)
			rec, e := w.protect(w.git(p), "1", "web", "sync")
			must(t, e)
			switch tc.name {
			case "content":
				rec.Changes = "changed"
			case "index":
				rec.Boundary = "changed"
			case "write":
				w = rejectRecord(t, w, recoveryName("1", "web"), 1)
			case "drop":
				w = rejectGit(t, w, 1, "stash", "drop")
			}
			wantError(t, w.restore(w.git(p), "1", "web", rec, true), tc.msg)
			verifyChanges(t, p)
			if gitTest(t, p, "rev-parse", "refs/dev-mgmt/recovery/1/web") != rec.Stash {
				t.Fatal("recovery ref lost after failed verification")
			}
		})
	}
}
func TestAdoptionRollback(t *testing.T) {
	for _, failRestore := range []bool{false, true} {
		t.Run(map[bool]string{false: "restored", true: "retained"}[failRestore], func(t *testing.T) {
			s := lab(t)
			p := s.repo("web", "main")
			gitTest(t, p, "switch", "-c", "topic")
			partialChanges(t, p)
			s.setup(Object{"web": Object{"path": "repos/web"}})
			w := s.workspace("lead")
			v := rejectGit(t, w, 1, "switch")
			if failRestore {
				v = rejectGit(t, v, 1, "stash", "apply")
			}
			_, e := adoptTask(v, createTaskArgs{ID: "1", Title: "接管", Repos: map[string]repoRequest{"web": {Branch: "topic"}}, Confirm: true})
			wantError(t, e, errInterrupted.Error())
			if gitTest(t, p, "branch", "--show-current") != "topic" || exists(s.tree("1", "web")) {
				t.Fatal("switched despite interruption")
			}
			if failRestore {
				wantError(t, e, "恢复冲突")
				info := s.ok("lead", "task recovery", Object{"id": "1"})["web"].(Object)
				if info["phase"] != "saved" {
					t.Fatal(info)
				}
				s.ok("lead", "task recover", Object{"id": "1", "repo": "web", "object": info["stash"], "confirm": true})
			}
			verifyChanges(t, p)
		})
	}
}

func TestRecoveryMetadata(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	p := s.tree("1", "web")
	partialChanges(t, p)
	saved, e := w.protect(at(p), "1", "web", "sync")
	must(t, e)
	gitTest(t, p, "stash", "apply", "--index", saved.Stash)
	verifyChanges(t, p)
	in := recoverArgs{ID: "1", Repo: "web", Object: saved.Stash, Verified: "逐项比对完成", Confirm: true}
	note := s.file(meta + "/tasks/1/recovery-web.md")
	must(t, os.MkdirAll(note, 0700))
	_, e = recoverTask(w, in)
	wantError(t, e, "")
	must(t, os.Remove(note))
	_, e = recoverTask(w, in)
	must(t, e)
	if content(t, note) != in.Verified || gitTest(t, p, "rev-parse", "refs/stash") != saved.Stash {
		t.Fatal("manual recovery changed stash or lost evidence")
	}
}

func TestGitCommandPrivacy(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	for _, input := range []string{sampleAssignment + "mock-value", "Authorization: " + "Bearer fixture", "-----BEGIN " + "PRIVATE KEY-----"} {
		wantError(t, safeText(input), "秘密")
		if strings.Contains(scrub([]byte(input)), input) {
			t.Fatal("error leaked a credential")
		}
	}
	if strings.Contains(scrub([]byte("see https://example.invalid/user/repo ")), "example.invalid") || len(scrub([]byte(strings.Repeat("x", 901)))) > 605 {
		t.Fatal("unsafe error output")
	}
	for _, n := range []string{"a/.ENV.dev", "file.PEM", "folder/id_ed25519", "a.key", "debug.log"} {
		if !protected(n) {
			t.Fatal("unprotected file", n)
		}
	}
	if protected(".env.example") {
		t.Fatal("template blocked")
	}
	_, e := rejectGit(t, w, 1, "remote").git(s.dir).remoteHash("missing", true)
	wantError(t, e, errInterrupted.Error())
	invalid := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte{0xff}, nil }, "status")
	_, e = invalid.git(s.dir).run("status")
	wantError(t, e, "UTF-8")
	p := s.file("large")
	write(t, p, strings.Repeat("x", 128*1024+500)+" "+sampleAssignment+"sample-placeholder\n")
	wantError(t, inspectContent(p), "脱敏")
	wantError(t, inspectContent(s.dir), "普通文件")
	wantError(t, inspectContent(s.file("missing")), "")
}
