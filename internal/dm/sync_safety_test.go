package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFetchSafety(t *testing.T) {
	s, original, remote := remoteSandbox(t)
	w := s.workspace("lead")
	in := fetchArgs{Repo: "web", Confirm: true}
	_, e := gitFetch(s.workspace("guest"), in)
	wantError(t, e, "职责")
	for _, a := range []fetchArgs{
		{Repo: "../web", Confirm: true}, {Repo: "unknown", Confirm: true}, {Repo: "web", Base: "refs/heads/main", Confirm: true},
		{Repo: "web", Base: "other", Confirm: true}, {Repo: "web", Base: "origin/-danger", Confirm: true},
		{Repo: "web", Base: "origin/no-such-branch", Confirm: true},
	} {
		_, e := gitFetch(w, a)
		wantError(t, e, "")
	}
	for _, tc := range []struct {
		n   int
		cmd []string
	}{
		{1, []string{"remote", "get-url"}}, {1, []string{"rev-parse", "--quiet"}},
		{2, []string{"rev-parse", "--quiet"}}, {1, []string{"update-ref"}},
	} {
		_, e = gitFetch(rejectGit(t, w, tc.n, tc.cmd...), in)
		wantError(t, e, "")
	}
	name := fetchFile("web", "main")
	_, e = gitFetch(rejectRecord(t, w, name, 1), in)
	wantError(t, e, errInterrupted.Error())
	result, e := gitFetch(w, in)
	must(t, e)
	pin := result.(fetched)
	r, g, e := w.repo("web")
	must(t, e)
	if pin.SHA != gitTest(t, remote, "rev-parse", "main") {
		t.Fatal("wrong remote")
	}
	sha, e := w.baseID("web", r, g, "main")
	must(t, e)
	if sha != pin.SHA {
		t.Fatal("stale base")
	}
	if s.ok("lead", "status", nil)["repositories"].(Object)["web"].(Object)["last_fetch"] == nil {
		t.Fatal("missing fetch state")
	}
	t.Run("invalid receipt", func(t *testing.T) {
		corruptRecord(t, w, name)
		_, e := gitFetch(w, in)
		wantError(t, e, "配置")
		_, e = w.baseID("web", r, g, "main")
		wantError(t, e, "配置")
		_, e = status(w, empty{})
		wantError(t, e, "配置")
	})
	changed := pin
	changed.Ref = "refs/remotes/other/main"
	must(t, w.save(name, changed))
	_, e = w.baseID("web", r, g, "main")
	wantError(t, e, "绑定变化")
	changed = pin
	changed.SHA = strings.Repeat("1", 40)
	must(t, w.save(name, changed))
	_, e = w.baseID("web", r, g, "main")
	wantError(t, e, "不一致")
	must(t, w.save(name, pin))
	gitTest(t, original, "remote", "set-url", "origin", original)
	_, e = gitFetch(w, in)
	wantError(t, e, "远端地址")
	gitTest(t, original, "remote", "set-url", "origin", remote)
	// Rewrite the bare fixture's main to an unrelated root commit.
	tree := gitTest(t, original, "rev-parse", "HEAD^{tree}")
	other := gitTest(t, original, "commit-tree", tree, "-m", "independent")
	gitTest(t, original, "push", "origin", other+":refs/heads/unrelated")
	gitTest(t, remote, "update-ref", "refs/heads/main", other, pin.SHA)
	bad, e := gitFetch(w, in)
	wantError(t, e, "REMOTE_REWRITTEN")
	ref := bad.(Object)["recovery_ref"].(string)
	if gitTest(t, original, "rev-parse", ref) != other || gitTest(t, original, "rev-parse", pin.Ref) != pin.SHA || gitTest(t, original, "rev-parse", "HEAD") != pin.SHA {
		t.Fatal("rewrote local base or lost new candidate")
	}
}

func TestSyncChecksAndRecovery(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("dev-1")
	p := s.tree("1", "web")
	original := s.file("repos/web")
	cat, e := w.catalog()
	must(t, e)
	r := cat.Repos["web"]
	r.Overrides = map[string]map[string]any{"git": {"sync_strategy": "rebase"}}
	cat.Repos["web"] = r
	must(t, w.save("repositories.yaml", cat))
	head := gitTest(t, p, "rev-parse", "HEAD")
	in := syncArgs{ID: "1", Repo: "web", BaseID: head, Confirm: true}
	_, e = gitSync(w, syncArgs{})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	unchanged, e := gitSync(w, in)
	must(t, e)
	if unchanged.(Object)["action"] != "unchanged" {
		t.Fatal("needless sync")
	}
	next := changeCommit(t, original, "upstream", "remote")
	_, e = gitSync(w, in)
	wantError(t, e, "base_id")
	in.BaseID = next
	in.Strategy = "overwrite"
	_, e = gitSync(w, in)
	wantError(t, e, "同步策略")
	in.Strategy = ""
	for _, tc := range []struct {
		n      int
		prefix []string
	}{
		{1, []string{"rev-parse", "--quiet"}}, {2, []string{"rev-parse", "--quiet"}},
		{1, []string{"merge-base"}}, {2, []string{"merge-base"}}, {3, []string{"merge-base"}},
		{1, []string{"update-ref"}}, {1, []string{"merge", "--ff-only"}},
	} {
		_, e := gitSync(rejectGit(t, w, tc.n, tc.prefix...), in)
		wantError(t, e, "")
		if gitTest(t, p, "rev-parse", "HEAD") != head {
			t.Fatal("base moved on refused sync")
		}
	}
	write(t, filepath.Join(p, "upstream"), "my file")
	_, e = gitSync(w, in)
	wantError(t, e, "本机文件")
	if content(t, filepath.Join(p, "upstream")) != "my file" {
		t.Fatal("overwrote untracked file")
	}
	must(t, os.Remove(filepath.Join(p, "upstream")))
	write(t, filepath.Join(p, ".env"), "secret")
	_, e = gitSync(w, in)
	wantError(t, e, "敏感")
	must(t, os.Remove(filepath.Join(p, ".env")))
	partialChanges(t, p)
	failed, e := gitSync(rejectGit(t, w, 1, "stash", "apply"), in)
	wantError(t, e, "恢复冲突")
	ref := failed.(Object)["recovery_ref"].(string)
	if gitTest(t, p, "rev-parse", ref) != head || gitTest(t, p, "rev-parse", "HEAD") != next {
		t.Fatal("original head or new base missing")
	}
	var rec recovery
	must(t, w.read(recoveryName("1", "web"), &rec))
	if rec.Phase != "saved" {
		t.Fatal("missing checkpoint")
	}
	_, e = recoverTask(w, recoverArgs{ID: "1", Repo: "web", Object: rec.Stash, Confirm: true})
	must(t, e)
	verifyChanges(t, p)
	_, e = gitSync(w, in)
	must(t, e)
	if s.task("1").Repos["web"].Synced != next {
		t.Fatal("missing sync receipt")
	}
	// A diverged private branch reads upstream and tracking metadata first.
	gitTest(t, p, "add", "main.txt")
	gitTest(t, p, "commit", "-qm", "local")
	in.BaseID = changeCommit(t, original, "upstream", "another")
	for n := 1; n <= 2; n++ {
		_, e = gitSync(rejectGit(t, w, n, "for-each-ref"), in)
		wantError(t, e, errInterrupted.Error())
	}
}
func TestSyncAppliedButNotVerified(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("dev-1")
	p := s.tree("1", "web")
	original := s.file("repos/web")
	for _, which := range []string{"new-head", "ancestry", "branch", "task", "receipt", "snapshot"} {
		t.Run(which, func(t *testing.T) {
			base := changeCommit(t, original, "feature", which)
			in := syncArgs{ID: "1", Repo: "web", BaseID: base, Confirm: true}
			v := w
			switch which {
			case "new-head":
				v = rejectGit(t, w, 3, "rev-parse", "--quiet", "--verify", "--end-of-options", "HEAD^{commit}")
			case "ancestry":
				v = rejectGit(t, w, 4, "merge-base")
			case "branch":
				v = interceptGit(t, w, 5, func(*exec.Cmd) ([]byte, error) { return []byte("refs/heads/other"), nil }, "symbolic-ref")
			case "task":
				v = rejectRecord(t, w, "/task.yaml", 1)
			case "receipt":
				v = rejectRecord(t, w, "/sync/web/", 1)
			case "snapshot":
				v = w
			}
			got, e := gitSync(v, in)
			if which == "snapshot" {
				must(t, e)
				if got.(Object)["snapshot_error"] != nil || got.(Object)["snapshot"] != nil || got.(Object)["action"] != "ff-only" {
					t.Fatal("unexpected preview generation")
				}
			} else {
				wantError(t, e, "")
			}
			if gitTest(t, p, "rev-parse", "HEAD") != base {
				t.Fatal("expected completed fast-forward")
			}
			retry, e := gitSync(w, in)
			must(t, e)
			if retry.(Object)["action"] != "unchanged" {
				t.Fatal("retried already applied operation")
			}
		})
	}
}
func TestSyncRealConflict(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("dev-1")
	p := s.tree("1", "web")
	original := changeCommit(t, p, "main.txt", "my work\n")
	updated := changeCommit(t, s.file("repos/web"), "main.txt", "upstream\n")
	write(t, filepath.Join(p, "draft"), "pending")
	result, e := gitSync(w, syncArgs{ID: "1", Repo: "web", BaseID: updated, Confirm: true})
	wantError(t, e, "同步未完成")
	ref := result.(Object)["recovery_ref"].(string)
	if gitTest(t, p, "rev-parse", ref) != original || gitTest(t, p, "ls-files", "-u") == "" {
		t.Fatal("missing rebase conflict or original head")
	}
	var rec recovery
	must(t, w.read(recoveryName("1", "web"), &rec))
	gitTest(t, p, "rebase", "--abort")
	_, e = recoverTask(w, recoverArgs{ID: "1", Repo: "web", Object: rec.Stash, Confirm: true})
	must(t, e)
	if content(t, filepath.Join(p, "draft")) != "pending" || gitTest(t, p, "rev-parse", "HEAD") != original || content(t, filepath.Join(p, "main.txt")) != "my work\n" {
		t.Fatal("abort did not restore original data")
	}
}
