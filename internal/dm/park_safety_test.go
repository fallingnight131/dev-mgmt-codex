package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInterruptedParkAndResume(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	item := s.task("1")
	item.State = "paused"
	must(t, item.save(w))
	tr := item.Repos["web"]
	name := "tasks/1/parking/web.yaml"
	args := Object{"id": "1", "repo": "web", "revision": item.Rev, "idle": true, "head": tr.Start, "confirm": true}
	s.interrupt("lead", "task park", args, "tasks/1/task.yaml", 1)
	path := s.tree("1", "web")
	if exists(path) || s.task("1").Repos["web"].Parked != "" {
		t.Fatal("incorrect crash window")
	}
	in := parkArgs{ID: "1", Repo: "web", Revision: item.Rev, Confirm: true, Head: tr.Start, Idle: true}
	for _, record := range []string{name, "repositories.yaml"} {
		brokenRecord(t, w, record, func() error { _, e := parkTree(w, in); return e })
	}
	var journal parkingRecord
	must(t, w.read(name, &journal))
	bad := journal
	bad.Branch = "some-other-branch"
	must(t, w.save(name, bad))
	_, e := parkTree(w, in)
	wantError(t, e, "归属变化")
	must(t, w.save(name, journal))
	check := in
	check.Confirm = false
	plan, e := parkTree(w, check)
	must(t, e)
	if plan.(Object)["removed"] != true {
		t.Fatal("did not report completed deletion")
	}
	check = in
	check.Head = "changed"
	_, e = parkTree(w, check)
	wantError(t, e, "中断前")
	_, e = parkTree(w, in)
	must(t, e)
	item = s.task("1")
	in.Revision = item.Rev
	_, e = parkTree(w, in)
	must(t, e)
	if item.Repos["web"].Parked != tr.Start {
		t.Fatal("missing recovery tip")
	}
	_, e = resumeTree(rejectGit(t, w, 1, "worktree", "add"), in)
	wantError(t, e, errInterrupted.Error())
	brokenRecord(t, w, "repositories.yaml", func() error { _, e := resumeTree(w, in); return e })
	must(t, os.MkdirAll(path, 0700))
	write(t, filepath.Join(path, "note"), "someone else")
	_, e = resumeTree(w, in)
	wantError(t, e, "")
	if content(t, filepath.Join(path, "note")) != "someone else" {
		t.Fatal("overwrote replacement directory")
	}
	must(t, os.Rename(path, s.file("preserved")))
	legitimate := item.Repos["web"].Worktree
	item.Repos["web"].Worktree = "repos/web"
	must(t, item.save(w))
	in.Revision = item.Rev
	_, e = resumeTree(w, in)
	wantError(t, e, "路径")
	item.Repos["web"].Worktree = legitimate
	item.Repos["web"].Parked = "obsolete"
	must(t, item.save(w))
	in.Revision = item.Rev
	_, e = resumeTree(w, in)
	wantError(t, e, "分支已变化")
	item.Repos["web"].Parked = tr.Start
	must(t, item.save(w))
	in.Revision = item.Rev
	_, e = resumeTree(rejectRecord(t, w, "/task.yaml", 1), in)
	wantError(t, e, errInterrupted.Error())
	write(t, filepath.Join(path, "new-file"), "user started editing")
	_, e = resumeTree(w, in)
	must(t, e)
	if gitTest(t, path, "rev-parse", "HEAD") != tr.Start || content(t, filepath.Join(path, "new-file")) != "user started editing" {
		t.Fatal("resume replaced user edits")
	}
}
func TestParkGuards(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	other := s.workspace("ops")
	item := s.task("1")
	in := parkArgs{ID: "1", Repo: "web", Revision: item.Rev, Head: item.Repos["web"].Start, Confirm: true, Idle: true}
	for _, f := range []func(*workspace, parkArgs) (any, error){parkTree, resumeTree} {
		_, e := f(other, in)
		wantError(t, e, "职责")
		bad := in
		bad.ID = "unknown"
		_, e = f(w, bad)
		wantError(t, e, "")
		bad = in
		bad.Revision++
		_, e = f(w, bad)
		wantError(t, e, "STALE_REVISION")
		_, e = f(w, in)
		wantError(t, e, "")
	}
	_, e := resumeTree(w, parkArgs{})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	item.State = "paused"
	item.Repos["web"].Attached = true
	must(t, item.save(w))
	in.Revision = item.Rev
	invalid := in
	invalid.Repo = "missing"
	_, e = parkTree(w, invalid)
	wantError(t, e, "仓库")
	for _, name := range []string{recoveryName("1", "web"), endpointsFile, acceptanceFile, "repositories.yaml"} {
		brokenRecord(t, w, name, func() error { _, e := parkTree(w, in); return e })
	}
	for _, prefix := range [][]string{{"rev-parse", "--quiet"}, {"rev-parse", "--absolute-git-dir"}} {
		_, e = parkTree(rejectGit(t, w, 1, prefix...), in)
		wantError(t, e, "")
	}
	file := filepath.Join(s.tree("1", "web"), "local.ignored")
	write(t, file, "local")
	_, e = parkTree(w, in)
	wantError(t, e, "忽略")
	if content(t, file) != "local" {
		t.Fatal("removed local file")
	}
	must(t, os.Remove(file))
	must(t, w.save(recoveryName("1", "web"), recovery{Phase: "saved"}))
	_, e = parkTree(w, in)
	wantError(t, e, "恢复记录")
	must(t, w.save(recoveryName("1", "web"), recovery{Phase: "verified"}))
	v := version{ID: "candidate", Input: composition{Tasks: []inputTask{{ID: "1"}}}}
	for _, snapshot := range []previewState{{Candidate: &v}, {Pending: &v.Input}} {
		must(t, w.save(previewFile, snapshot))
		_, e = parkTree(w, in)
		wantError(t, e, "挂接") // only the live binding remains, the retired list has no effect
	}
	must(t, w.save(previewFile, previewState{}))
	for _, state := range []acceptance{{Active: &batch{Version: v}}, {Queue: []queued{{Request: request{Task: "1"}}}}} {
		must(t, w.save(acceptanceFile, state))
		_, e = parkTree(w, in)
		wantError(t, e, "验收")
	}
	must(t, w.save(acceptanceFile, acceptance{}))
	_, e = parkTree(w, in)
	wantError(t, e, "挂接")
	in.Detached = true
	_, e = parkTree(rejectRecord(t, w, "/parking/", 1), in)
	wantError(t, e, errInterrupted.Error())
	_, e = parkTree(rejectGit(t, w, 1, "worktree", "remove"), in)
	wantError(t, e, errInterrupted.Error())
	if !exists(s.tree("1", "web")) || s.task("1").Repos["web"].Parked != "" {
		t.Fatal("reported failed removal as parked")
	}
}

func TestExperimentCloseCheckpoints(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.ok("lead", "session bind", Object{"session": Object{"id": "writer", "role": "research"}, "confirm": true})
	w := s.workspace("writer")
	a := experimentArgs{ID: "demo", Repo: "web", Confirm: true, Evidence: "已保存"}
	for _, bad := range []experimentArgs{{}, {ID: "../bad", Confirm: true}, {ID: "demo", Repo: "web", Confirm: true}, a} {
		_, e := experimentClose(w, bad)
		wantError(t, e, "")
	}
	_, e := experimentCreate(w, a)
	must(t, e)
	_, e = experimentClose(s.workspace("lead"), a)
	wantError(t, e, "所有权")
	brokenRecord(t, w, "repositories.yaml", func() error { _, e := experimentClose(w, a); return e })
	name := "local/experiments/demo/web.yaml"
	_, e = experimentClose(rejectRecord(t, w, name, 1), a)
	wantError(t, e, errInterrupted.Error())
	for _, prefix := range [][]string{{"rev-parse", "--absolute-git-dir"}, {"rev-parse", "--quiet"}, {"worktree", "remove"}} {
		_, e = experimentClose(rejectGit(t, w, 1, prefix...), a)
		wantError(t, e, "")
	}
	path := s.file("worktrees/experiments/demo/web")
	gitTest(t, path, "switch", "-c", "other")
	_, e = experimentClose(w, a)
	wantError(t, e, "登记不符")
	gitTest(t, path, "switch", "--detach")
	_, e = experimentClose(rejectRecord(t, w, name, 2), a)
	wantError(t, e, errInterrupted.Error())
	if exists(path) {
		t.Fatal("did not exercise post-removal failure")
	}
	changed := a
	changed.Evidence = "changed"
	_, e = experimentClose(w, changed)
	wantError(t, e, "结论")
	_, e = experimentClose(w, a)
	must(t, e)
	var saved experiment
	must(t, w.read(name, &saved))
	if saved.State != "closed" || saved.Evidence != a.Evidence {
		t.Fatal("lost experiment evidence")
	}
}
