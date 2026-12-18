package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestIdentityOverridesAndStorage(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	const mail = "team@example.invalid"
	user := identity{"Developer", mail}
	in := addPerson{ID: "team", identity: user, Confirm: true}
	for _, i := range []identity{{"", "a@b"}, {"Trailing ", mail}, {"A\nB", mail}, {"A", "a@b@c"}, {"B", "missing"}, {"C", "punctuation<@a"}} {
		bad := in
		bad.identity = i
		_, e := addIdentity(w, bad)
		wantError(t, e, "无效")
	}
	_, e := addIdentity(w, addPerson{})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	_, e = addIdentity(w, addPerson{Confirm: true, ID: "../bad"})
	wantError(t, e, "ID")
	file, e := identityPath()
	must(t, e)
	release, e := acquire(file + ".lock")
	must(t, e)
	_, e = addIdentity(w, in)
	release()
	wantError(t, e, "BUSY")
	previous := content(t, file)
	write(t, file, "oops: [")
	_, e = addIdentity(w, in)
	wantError(t, e, "配置")
	_, e = listIdentities(w, empty{})
	wantError(t, e, "配置")
	_, e = lookup("test")
	wantError(t, e, "配置")
	if content(t, file) != "oops: [" {
		t.Fatal("replaced invalid identity store")
	}
	write(t, file, previous)
	_, e = addIdentity(w, in)
	must(t, e)
	for _, u := range []usePerson{
		{ID: "team"}, {ID: "team", Repo: "invalid/name", Confirm: true},
		{ID: "team", Repo: "app", Alias: "other", Confirm: true}, {ID: "team", Alias: "bad@alias", Confirm: true},
	} {
		_, e := useIdentity(w, u)
		wantError(t, e, "")
	}
	_, e = useIdentity(w, usePerson{ID: "team", Repo: "app", Confirm: true})
	must(t, e)
	for _, tc := range []struct{ repo, once, want string }{{"app", "", mail}, {"web", "", "test@example.invalid"}, {"app", "test", "test@example.invalid"}} {
		got, e := w.person(tc.repo, tc.once)
		must(t, e)
		if got.Email != tc.want {
			t.Fatal("wrong scoped identity")
		}
	}
	_, e = listIdentities(w, empty{})
	must(t, e)
	_, e = useIdentity(w, usePerson{ID: "test", Alias: "chosen", Confirm: true})
	must(t, e)
	must(t, w.save(previewFile, previewState{}))
	_, e = useIdentity(w, usePerson{ID: "team", Alias: "new", Confirm: true})
	wantError(t, e, "个人主干")
	t.Run("corrupt local binding", func(t *testing.T) {
		corruptRecord(t, w, identityFile)
		_, e := listIdentities(w, empty{})
		wantError(t, e, "配置")
		_, e = useIdentity(w, usePerson{ID: "test", Confirm: true})
		wantError(t, e, "配置")
		_, e = w.person("app", "")
		wantError(t, e, "配置")
		_, e = w.personalBranch()
		wantError(t, e, "配置")
	})
	must(t, w.save(identityFile, bindings{}))
	_, e = w.personalBranch()
	wantError(t, e, "别名")
	t.Setenv("DEV_MGMT_HOME", "relative")
	_, e = addIdentity(w, in)
	wantError(t, e, "绝对路径")
	_, e = loadLibrary()
	wantError(t, e, "绝对路径")
	t.Setenv("DEV_MGMT_HOME", file)
	_, e = identityPath()
	wantError(t, e, "目录")
	t.Setenv("DEV_MGMT_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	_, e = identityPath()
	wantError(t, e, "")
	profile := t.TempDir()
	t.Setenv("HOME", profile)
	t.Setenv("USERPROFILE", profile)
	path, e := identityPath()
	must(t, e)
	if path != filepath.Join(profile, meta, "git-identities.yaml") {
		t.Fatal("wrong personal library path")
	}
}
func TestGitRefAndEnvironmentSafety(t *testing.T) {
	s := lab(t)
	p := s.repo("web", "main")
	w := s.workspace("lead")
	g := w.git(p)
	_, e := g.as(identity{}).run("status")
	wantError(t, e, "无效")
	fake := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("Wrong <wrong@example.invalid> 12 +0000"), nil }, "var")
	wantError(t, (identity{"Intended", "a@b"}).verify(fake.git(p)), "身份不一致")
	gitTest(t, p, "remote", "add", "origin", p)
	gitTest(t, p, "remote", "set-url", "--add", "origin", s.dir)
	_, e = g.remoteBranches("origin")
	wantError(t, e, "不唯一")
	_, e = g.remoteBranches("nope")
	wantError(t, e, "未登记")
	_, e = rejectGit(t, w, 1, "remote", "get-url").git(p).remoteHash("origin", true)
	wantError(t, e, errInterrupted.Error())
	gitTest(t, p, "remote", "add", "missing", s.file("empty.git"))
	_, e = g.remoteBranches("missing")
	wantError(t, e, "ls-remote")
	if samePath(s.file("absent"), p) {
		t.Fatal("missing path matched")
	}
	sub := filepath.Join(p, "folder")
	must(t, os.MkdirAll(sub, 0700))
	wantError(t, at(sub).root(), "仓库根")
	for _, b := range []string{"", "HEAD", "@", "-f", "refs/heads/main", "traversal/../main"} {
		wantError(t, g.branchName(b), "")
	}
	lock := filepath.Join(p, ".git", "index.lock")
	write(t, lock, "another process")
	wantError(t, g.idle(), "index.lock")
	if content(t, lock) != "another process" {
		t.Fatal("removed git lock")
	}
	must(t, os.Remove(lock))
	wantError(t, rejectGit(t, w, 1, "ls-files", "-u").git(p).idle(), errInterrupted.Error())
	unresolved := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("100644 unresolved\x00"), nil }, "ls-files", "-u")
	wantError(t, unresolved.git(p).idle(), "未解决")
}
