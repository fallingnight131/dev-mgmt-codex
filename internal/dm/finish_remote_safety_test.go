package dm

import (
	"errors"
	"testing"
)

func TestFinishRemoteLostReplyAndRecreation(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	w := s.workspace("lead")
	id := "1"
	head := changeCommit(t, s.tree(id, "web"), "head", "keep")
	s.publish(id)
	s.ok("lead", "task archived", s.archiveInput(s.finishInput(id, "single", true)))
	req := retireRemoteArgs{ID: id, Repo: "web", Account: "tester", Evidence: "origin owner and protected branches reviewed"}
	_, e := retireRemote(w, retireRemoteArgs{ID: "missing", Account: "tester", Evidence: "verified"})
	if e == nil {
		t.Fatal("unknown task")
	}
	name := "tasks/1/retire/web-remote.yaml"
	ref := "refs/dev-mgmt/finished/1/" + head
	gitTest(t, repo, "update-ref", "-d", ref, head)
	_, e = retireRemote(w, req)
	wantError(t, e, "本地保留")
	gitTest(t, repo, "update-ref", ref, head)
	brokenRecord(t, w, name, func() error { _, e := retireRemote(w, req); return e })
	for _, args := range [][]string{{"remote", "get-url"}, {"merge-base", "--is-ancestor"}, {"rev-parse", "--quiet", "--verify", "--end-of-options", ref + "^{commit}"}, {"ls-remote", "--heads"}} {
		if _, e := retireRemote(rejectGit(t, w, 1, args...), req); e == nil {
			t.Fatal(args)
		}
	}
	plan := func() {
		req.Confirm = false
		result, e := retireRemote(w, req)
		must(t, e)
		req.Plan = result.(Object)["plan"].(string)
		req.Confirm = true
	}
	plan()
	if _, e = retireRemote(rejectRecord(t, w, name, 1), req); !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	if _, e = retireRemote(rejectGit(t, w, 1, "push"), req); e == nil {
		t.Fatal("failed push")
	}
	if gitTest(t, remote, "rev-parse", "feat/1") != head {
		t.Fatal("lost remote before authorization")
	}
	_, e = retireRemote(w, req)
	wantError(t, e, "PLAN_CHANGED")
	plan()
	_, e = retireRemote(rejectGit(t, w, 2, "ls-remote", "--heads"), req)
	wantError(t, e, "回执")
	retry, e := retireRemote(w, req)
	must(t, e)
	if retry.(Object)["state"] != "absent" {
		t.Fatal(retry)
	}
	gitTest(t, remote, "update-ref", "refs/heads/feat/1", head)
	_, e = retireRemote(w, req)
	wantError(t, e, "再次出现")
	if gitTest(t, remote, "rev-parse", "feat/1") != head {
		t.Fatal("reused old permission")
	}
}

func TestFinishRemoteSquashedReview(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	head := changeCommit(t, s.tree("1", "web"), "a", "keep")
	s.publish("1")
	gitTest(t, repo, "merge", "--squash", "feat/1")
	gitTest(t, repo, "commit", "-qm", "accepted")
	merged := gitTest(t, repo, "rev-parse", "HEAD")
	s.receiptFor("1", head, "main", "merged", merged)
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("1", "single", false)))
	w := s.workspace("lead")
	req := retireRemoteArgs{ID: "1", Repo: "web", Account: "tester", Evidence: "verified"}
	s.ok("lead", "git fetch", Object{"repo": "web", "base": "main", "confirm": true})
	_, e := retireRemote(w, req)
	wantError(t, e, "未进入正式目标")
	gitTest(t, repo, "push", "origin", "main")
	s.ok("lead", "git fetch", Object{"repo": "web", "base": "main", "confirm": true})
	if _, e := retireRemote(w, req); e != nil {
		t.Fatal(e)
	}
	s.create("2", "web")
	brokenRecord(t, w, "tasks/2/task.yaml", func() error { _, e := retireRemote(w, req); return e })
}
