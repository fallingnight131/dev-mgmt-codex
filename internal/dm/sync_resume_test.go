package dm

import (
	"path/filepath"
	"testing"
)

func syncFixture(t *testing.T) (sandbox, string, string) {
	t.Helper()
	s, repo, _ := remoteSandbox(t)
	changeCommit(t, s.tree("1", "web"), "selection", "A")
	s.derive("1", "2", "local")
	b := s.tree("2", "web")
	changeCommit(t, b, "speed", "B")
	changeCommit(t, repo, "other", "C")
	return s, repo, b
}
func (s sandbox) plannedSyncArgs(strategy string) syncArgs {
	s.t.Helper()
	req := Object{"strategy": strategy}
	p := s.planSync("2", req)
	return syncArgs{ID: "2", Repo: "web", Strategy: strategy, Plan: p["plan"].(string), BaseID: p["base_id"].(string), Confirm: true}
}

func TestSyncResumeInterrupted(t *testing.T) {
	for _, tc := range []string{"prepare", "merge", "rebase", "stash", "command"} {
		t.Run(tc, func(t *testing.T) {
			s, _, b := syncFixture(t)
			partialChanges(t, b)
			strategy := "rebase"
			if tc == "merge" {
				strategy = "merge"
			}
			in := s.plannedSyncArgs(strategy)
			before := gitTest(t, b, "rev-parse", "HEAD")
			w := s.workspace("dev-2")
			var fault *workspace
			switch tc {
			case "prepare":
				fault = rejectRecord(t, w, "tasks/2/task.yaml", 1)
			case "command":
				fault = rejectGit(t, w, 1, "rebase")
			case "stash":
				fault = rejectGit(t, w, 1, "stash", "apply")
			default:
				fault = rejectRecord(t, w, "tasks/2/task.yaml", 2)
			}
			_, err := gitSync(fault, in)
			wantError(t, err, "")
			tr := s.task("2").Repos["web"]
			if tc == "prepare" {
				if tr.PendingSync != nil || gitTest(t, b, "rev-parse", "HEAD") != before {
					t.Fatal("moved before checkpoint")
				}
				verifyChanges(t, b)
				return
			}
			if tr.PendingSync == nil || tr.PendingSync.Sync.Before != before || tr.Origin.Main != "" {
				t.Fatal(tr)
			}
			current := gitTest(t, b, "rev-parse", "HEAD")
			req := Object{"id": "2", "repo": "web"}
			if tc == "command" || tc == "stash" {
				s.refused("dev-2", "git sync-resume", req, "task recovery")
				var r recovery
				must(t, w.read(recoveryName("2", "web"), &r))
				_, e := recoverTask(w, recoverArgs{ID: "2", Repo: "web", Object: r.Stash, Confirm: true})
				must(t, e)
			}
			verifyChanges(t, b)
			s.refused("dev-2", "git push", req, "SYNC_PENDING")
			s.refused("lead", "git sync-plan", req, "SYNC_PENDING")
			if _, e := w.retirement(s.task("2"), "web"); e != errSyncPending {
				t.Fatal(e)
			}
			p := s.ok("lead", "git sync-resume", req)
			if p["after"] != current || p["before"] != before || (tc == "command") != (p["action"] == "aborted") {
				t.Fatal(p)
			}
			req["plan"], req["confirm"], req["evidence"] = p["plan"], true, "检查真实 Git 历史、内容与暂存边界"
			s.refused("lead", "git sync-resume", req, "写入者")
			req["plan"] = "stale"
			s.refused("dev-2", "git sync-resume", req, "计划")
			req["plan"] = p["plan"]
			s.ok("dev-2", "git sync-resume", req)
			s.refused("dev-2", "git sync-resume", req, "没有待核实")
			tr = s.task("2").Repos["web"]
			if tr.PendingSync != nil || gitTest(t, b, "rev-parse", "HEAD") != current || (tc == "command") != (tr.Origin.Main == "") {
				t.Fatal(tr)
			}
			if tc == "rebase" && tr.Origin.Applied != gitTest(t, b, "rev-parse", "HEAD^") {
				t.Fatal("lost parent mapping")
			}
			verifyChanges(t, b)
		})
	}
}

func TestSyncResumeAfterRealConflict(t *testing.T) {
	s, repo, b := syncFixture(t)
	old := gitTest(t, b, "rev-parse", "HEAD")
	changeCommit(t, repo, "selection", "conflicting change")
	write(t, filepath.Join(b, "personal"), "preserve")
	w := s.workspace("dev-2")
	_, err := gitSync(w, s.plannedSyncArgs("merge"))
	wantError(t, err, "MERGE_REVIEW_REQUIRED")
	if gitTest(t, b, "rev-parse", "HEAD") != old || s.task("2").Repos["web"].PendingSync != nil || content(t, filepath.Join(b, "personal")) != "preserve" {
		t.Fatal("preflight changed worktree")
	}
	_, err = gitSync(w, s.plannedSyncArgs("rebase"))
	wantError(t, err, "同步未完成")
	req := Object{"id": "2", "repo": "web"}
	s.fail("dev-2", "git sync-resume", req)
	gitTest(t, b, "rebase", "--abort")
	var r recovery
	must(t, w.read(recoveryName("2", "web"), &r))
	_, err = recoverTask(w, recoverArgs{ID: "2", Repo: "web", Object: r.Stash, Confirm: true})
	must(t, err)
	p := s.ok("dev-2", "git sync-resume", req)
	if p["action"] != "aborted" || gitTest(t, b, "rev-parse", "HEAD") != old || content(t, filepath.Join(b, "personal")) != "preserve" {
		t.Fatal(p)
	}
	req["plan"], req["confirm"], req["evidence"] = p["plan"], true, "已取消变基，检查原提交与本地文件"
	s.ok("dev-2", "git sync-resume", req)
	if s.task("2").Repos["web"].Origin.Landed != "" {
		t.Fatal("abort marked the parent delivered")
	}
}

func TestSyncResumeAfterDrift(t *testing.T) {
	s, _, b := syncFixture(t)
	w := s.workspace("dev-2")
	_, err := gitSync(rejectRecord(t, w, "tasks/2/task.yaml", 2), s.plannedSyncArgs("rebase"))
	wantError(t, err, errInterrupted.Error())
	req := Object{"id": "2", "repo": "web"}
	s.ok("dev-2", "git sync-resume", req)
	changeCommit(t, b, "other-new", "unrelated newer work")
	s.refused("dev-2", "git sync-resume", req, "变基提交范围异常")
	tr := s.task("2")
	cp := tr.Repos["web"].PendingSync
	gitTest(t, b, "update-ref", cp.Ref, "HEAD")
	s.refused("dev-2", "git sync-resume", req, "恢复引用")
	cp.Sync.Inherited++
	must(t, tr.save(w))
	s.refused("dev-2", "git sync-resume", req, "同步记录")
}
