package dm

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func remoteSandbox(t *testing.T) (sandbox, string, string) {
	t.Helper()
	s := lab(t)
	original := s.repo("web", "main")
	remote := s.file("remote.git")
	gitTest(t, s.dir, "init", "--bare", "-q", "-b", "main", remote)
	gitTest(t, original, "remote", "add", "origin", remote)
	gitTest(t, original, "push", "origin", "main")
	s.setup(Object{"web": Object{"path": "repos/web"}})
	s.create("1", "web")
	return s, original, remote
}
func changeCommit(t *testing.T, dir, file, body string) string {
	t.Helper()
	write(t, filepath.Join(dir, file), body)
	gitTest(t, dir, "add", "--", file)
	gitTest(t, dir, "commit", "-qm", "fixture "+file)
	return gitTest(t, dir, "rev-parse", "HEAD")
}

func TestBindAndDeliveryGuards(t *testing.T) {
	s, _, remote := remoteSandbox(t)
	w := s.workspace("lead")
	dev := s.workspace("dev-1")
	p := s.tree("1", "web")
	g := at(p)
	item := s.task("1")
	binding := bindRemoteArgs{ID: "1", Repo: "web", Confirm: true, Revision: item.Rev, Delivery: item.Repos["web"].Delivery}
	_, e := bindRemote(dev, binding)
	wantError(t, e, "职责")
	for _, modify := range []func(*bindRemoteArgs){
		func(a *bindRemoteArgs) { a.Confirm = false }, func(a *bindRemoteArgs) { a.ID = "none" },
		func(a *bindRemoteArgs) { a.Revision-- }, func(a *bindRemoteArgs) { a.Repo = "none" },
		func(a *bindRemoteArgs) { a.Delivery.PushRemote = "other" }, func(a *bindRemoteArgs) { a.Delivery.TargetRemote = "other" },
		func(a *bindRemoteArgs) { a.Delivery.Source = "main" },
	} {
		a := binding
		modify(&a)
		_, e := bindRemote(w, a)
		wantError(t, e, "")
		if s.task("1").Rev != item.Rev {
			t.Fatal("binding changed after rejection")
		}
	}
	_, e = bindRemote(rejectRecord(t, w, "/task.yaml", 1), binding)
	wantError(t, e, errInterrupted.Error())
	_, e = bindRemote(w, binding)
	must(t, e)
	for _, record := range []string{"state/conflicts/case-x.yaml", "repositories.yaml", identityFile} {
		brokenRecord(t, w, record, func() error { return w.checkDelivery(item, "web", g) })
	}
	item.Depends = []string{"unknown"}
	wantError(t, w.checkDelivery(item, "web", g), "")
	item.Depends = []string{"1"}
	wantError(t, w.checkDelivery(item, "web", g), "依赖")
	in := pushArgs{ID: "1", Repo: "web"}
	_, e = gitPush(w, in)
	wantError(t, e, "WRITER_MISMATCH")
	_, e = gitPush(dev, in)
	wantError(t, e, "远端账号")
	in.Account = "tester"
	_, e = gitPush(dev, in)
	wantError(t, e, "没有新提交")
	gitTest(t, p, "remote", "set-url", "--push", "origin", s.file("changed.git"))
	_, e = gitPush(dev, in)
	wantError(t, e, "远端缺失")
	if gitTest(t, remote, "for-each-ref", "refs/heads/feat") != "" {
		t.Fatal("pushed during preflight")
	}
}
func TestPushLostReceipt(t *testing.T) {
	s, _, remote := remoteSandbox(t)
	w := s.workspace("dev-1")
	p := s.tree("1", "web")
	head := changeCommit(t, p, "x.txt", "first")
	in := pushArgs{ID: "1", Repo: "web", Account: "tester"}
	for _, cmd := range []string{"log", "ls-remote"} {
		_, e := gitPush(rejectGit(t, w, 1, cmd), in)
		wantError(t, e, errInterrupted.Error())
	}
	fake := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte(head + "\x00dev-mgmt: local preview only"), nil }, "log")
	_, e := gitPush(fake, in)
	wantError(t, e, "临时预览")
	plan, e := gitPush(w, in)
	must(t, e)
	in.Confirm = true
	_, e = gitPush(w, in)
	wantError(t, e, "PLAN_CHANGED")
	in.Plan = plan.(Object)["plan"].(string)
	_, e = gitPush(rejectGit(t, w, 1, "push"), in)
	wantError(t, e, errInterrupted.Error())
	if gitTest(t, remote, "for-each-ref", "refs/heads/feat") != "" {
		t.Fatal("unexpected remote write")
	}
	_, e = gitPush(rejectGit(t, w, 2, "ls-remote"), in)
	wantError(t, e, "未能核实")
	if s.task("1").Repos["web"].Pushed != "" || gitTest(t, remote, "rev-parse", "feat/1") != head {
		t.Fatal("lost response was treated as success")
	}
	// Re-read the target and prohibit even a second push for the same commit.
	in.Confirm = false
	plan, e = gitPush(w, in)
	must(t, e)
	in.Confirm = true
	in.Plan = plan.(Object)["plan"].(string)
	observe := *w
	observe.gitOutput = func(cmd *exec.Cmd) ([]byte, error) {
		if gitArgs(cmd)[0] == "push" {
			t.Fatal("repeated push after lost response")
		}
		return w.gitOutput(cmd)
	}
	_, e = gitPush(rejectRecord(t, &observe, "/task.yaml", 1), in)
	wantError(t, e, errInterrupted.Error())
	result, e := gitPush(&observe, in)
	must(t, e)
	if result.(Object)["verified"] != head {
		t.Fatal("wrong recovered receipt")
	}
	item := s.task("1")
	_, e = bindRemote(s.workspace("lead"), bindRemoteArgs{ID: "1", Repo: "web", Revision: item.Rev, Confirm: true, Delivery: item.Repos["web"].Delivery})
	wantError(t, e, "已有交付")
	changeCommit(t, p, "x.txt", "second")
	in.Confirm = false
	_, e = gitPush(w, in)
	must(t, e)
	// A remote administrator replaced or deleted the recorded source.
	gitTest(t, remote, "update-ref", "refs/heads/feat/1", "refs/heads/main", head)
	_, e = gitPush(w, in)
	wantError(t, e, "未登记更新")
	gitTest(t, remote, "update-ref", "-d", "refs/heads/feat/1")
	_, e = gitPush(w, in)
	wantError(t, e, "已被删除")
	if gitTest(t, remote, "for-each-ref", "refs/heads/feat") != "" {
		t.Fatal("silently recreated source")
	}
	in.Recreate = true
	plan, e = gitPush(w, in)
	must(t, e)
	in.Confirm = true
	in.Plan = plan.(Object)["plan"].(string)
	observe = *w
	observe.gitOutput = func(cmd *exec.Cmd) ([]byte, error) {
		if gitArgs(cmd)[0] == "push" {
			gitTest(t, remote, "update-ref", "refs/heads/feat/1", head)
		}
		return w.gitOutput(cmd)
	}
	_, e = gitPush(&observe, in)
	wantError(t, e, "")
	if gitTest(t, remote, "rev-parse", "feat/1") != head {
		t.Fatal("lost concurrently recreated source")
	}
	_, e = gitPush(w, in)
	wantError(t, e, "REMOTE_CHANGED")
	gitTest(t, remote, "update-ref", "-d", "refs/heads/feat/1", head)
	_, e = gitPush(w, in)
	must(t, e)
}

func TestReviewReceipts(t *testing.T) {
	s, _, _ := remoteSandbox(t)
	w := s.workspace("lead")
	item := s.task("1")
	tr := item.Repos["web"]
	tr.Pushed = tr.Start
	tr.Delivery.Platform = "github"
	must(t, item.save(w))
	in := reviewArgs{ID: "1", Repo: "web", Platform: "github", Source: "feat/1", Target: "main", URL: "https://example.invalid/team/project/pull/1", Head: tr.Pushed, State: "open", Evidence: "checked"}
	_, e := recordReview(s.workspace("ops"), in)
	wantError(t, e, "负责会话")
	for _, edit := range []func(*reviewArgs){
		func(a *reviewArgs) { a.ID = "missing" }, func(a *reviewArgs) { a.Repo = "missing" }, func(a *reviewArgs) { a.Head = "stale" },
		func(a *reviewArgs) { a.Platform = "gitlab" }, func(a *reviewArgs) { a.State = "unknown" }, func(a *reviewArgs) { a.State = "merged" },
	} {
		next := in
		edit(&next)
		_, e := recordReview(w, next)
		wantError(t, e, "")
	}
	for _, part := range []string{"/reviews/", "/task.yaml"} {
		_, e = recordReview(rejectRecord(t, w, part, 1), in)
		wantError(t, e, errInterrupted.Error())
	}
	if s.task("1").Repos["web"].Review != "" {
		t.Fatal("recorded unconfirmed review")
	}
	_, e = recordReview(w, in)
	must(t, e)
	other := in
	other.URL += "2"
	_, e = recordReview(w, other)
	wantError(t, e, "原链接")
	in.State = "merged"
	in.Merged = strings.Repeat("a", 40)
	_, e = recordReview(w, in)
	must(t, e)
	if s.task("1").Repos["web"].Merged != in.Merged {
		t.Fatal("missing merge commit")
	}
	changeCommit(t, s.tree("1", "web"), "new", "untested")
	_, e = recordReview(w, in)
	must(t, e)
	if s.task("1").Repos["web"].ReviewHead != in.Head {
		t.Fatal("receipt drifted to a newer commit")
	}
}
