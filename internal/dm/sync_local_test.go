package dm

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyLocalMergeReplay(t *testing.T) {
	s, repo, b := syncFixture(t)
	a := s.tree("1", "web")
	aTip := gitTest(t, a, "rev-parse", "HEAD")
	gitTest(t, b, "switch", "-c", "side")
	side := changeCommit(t, b, "side", "side fix")
	gitTest(t, b, "switch", "-")
	changeCommit(t, b, "own", "second")
	gitTest(t, b, "merge", "--no-ff", "--no-edit", side)
	s.publish("1")
	old := s.publish("2")
	w := s.workspace("dev-2")
	output := w.gitOutput
	w.gitOutput = func(cmd *exec.Cmd) ([]byte, error) {
		switch gitArgs(cmd)[0] {
		case "fetch", "ls-remote", "push", "pull":
			t.Fatal("contacted server")
		}
		return output(cmd)
	}
	in := syncArgs{ID: "2", Repo: "web", LocalBase: "main", Strategy: "rebase", Confirm: true}
	plan, e := gitSyncPlan(w, in)
	must(t, e)
	p := plan.(syncPlan)
	if p.Base != gitTest(t, repo, "rev-parse", "main") || p.PublishRisk == "" || p.Graph == nil || len(p.Graph.Merges) != 1 || p.Rewrite.Expected != old || p.Inherited != 1 {
		t.Fatal(p)
	}
	_, e = p.verifyMerges(at(b), old)
	wantError(t, e, "重放后")
	in.Plan, in.BaseID = p.Plan, p.Base
	out, e := gitSync(w, in)
	must(t, e)
	tr := s.task("2").Repos["web"]
	if tr.PendingSync != nil || tr.Rewrite == nil || tr.Origin.boundary() == aTip || gitTest(t, b, "rev-list", "--count", "--merges", "main..HEAD") != "1" || out.(Object)["remote_checked"] != false {
		t.Fatal(tr, out)
	}
	if gitTest(t, b, "rev-parse", "side") != side || gitTest(t, a, "rev-parse", "HEAD") != aTip || gitTest(t, s.file("remote.git"), "rev-parse", tr.Delivery.Source) != old {
		t.Fatal("another ref moved")
	}
	if gitTest(t, b, "show", tr.Origin.boundary()+":selection") != "A" || content(t, filepath.Join(b, "side")) != "side fix" {
		t.Fatal("lost changes")
	}
}
func TestLocalBaseScope(t *testing.T) {
	s, _, _, _ := publishedBranch(t)
	w := s.workspace("dev-1")
	in := syncArgs{ID: "1", Repo: "web", Strategy: "rebase", LocalBase: "other"}
	_, e := gitSyncPlan(w, in)
	wantError(t, e, "本地主干")
	in.LocalBase = "refs/heads/main"
	in.ParentVersion = "pushed"
	_, e = gitSyncPlan(w, in)
	wantError(t, e, "父版本")
	in.ParentVersion = ""
	plan, e := gitSyncPlan(w, in)
	must(t, e)
	p := plan.(syncPlan)
	if p.Graph != nil || p.FetchBase != "" || p.Replay == "" || p.Action != "rebase" {
		t.Fatal(p)
	}
	in.LocalBase = "origin/main"
	_, e = gitSyncPlan(w, in)
	must(t, e)
	tr := s.task("1").Repos["web"]
	_, e = at(s.dir).localSyncBase(tr, repository{}, "main")
	wantError(t, e, "不可用")
	b := s.tree("1", "web")
	gitTest(t, b, "switch", "-c", "side")
	side := changeCommit(t, b, "side", "side fix")
	gitTest(t, b, "switch", "-")
	gitTest(t, b, "merge", "--no-ff", "--no-commit", side)
	head := changeCommit(t, b, "extra", "hand edit")
	_, e = gitSyncPlan(w, in)
	wantError(t, e, "手工解决")
	if gitTest(t, b, "rev-parse", "HEAD") != head {
		t.Fatal("mutated on preflight")
	}
	_, _, _, e = at(b).graphShape(p.Base, head)
	wantError(t, e, "以外")
	_, _, _, e = at(b).graphShape(strings.Repeat("0", 40), head)
	wantError(t, e, "")
}
