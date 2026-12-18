package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetirementProof(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	item := s.task("1")
	tr := item.Repos["web"]
	original := s.file("repos/web")
	p := s.tree("1", "web")
	proof := func() error { _, e := w.retirement(item, "web"); return e }
	for _, record := range []string{identityFile, "repositories.yaml", recoveryName("1", "web")} {
		brokenRecord(t, w, record, proof)
	}
	tr.Branch = "main"
	wantError(t, proof(), "归属")
	tr.Branch = "feat/1"
	must(t, w.save(recoveryName("1", "web"), recovery{Phase: "saved"}))
	wantError(t, proof(), "待恢复")
	must(t, w.save(recoveryName("1", "web"), recovery{Phase: "verified"}))
	for _, prefix := range [][]string{{"rev-parse", "--quiet"}, {"rev-parse", "--absolute-git-dir"}} {
		_, e := rejectGit(t, w, 1, prefix...).retirement(item, "web")
		wantError(t, e, errInterrupted.Error())
	}
	tr.Base = "missing"
	wantError(t, proof(), "缺少本地基线")
	tr.Base = "main"
	gitTest(t, p, "switch", "--detach")
	wantError(t, proof(), "登记不符")
	gitTest(t, p, "switch", "feat/1")
	tr.Pushed = changeCommit(t, p, "feature", "published")
	tr.Review = "https://example.invalid/project/pull/9"
	wantError(t, proof(), "核实合入")
	tr.Review = ""
	_, e := rejectGit(t, w, 1, "merge-base").retirement(item, "web")
	wantError(t, e, errInterrupted.Error())
	wantError(t, proof(), "未进入本地基线")
	tr.Merged = tr.Pushed
	wantError(t, proof(), "尚未进入基线")
	tr.Merged = tr.Start
	wantError(t, proof(), "保留分支")
	gitTest(t, original, "merge", "--squash", "feat/1")
	gitTest(t, original, "commit", "-qm", "squashed")
	tr.Merged = gitTest(t, original, "rev-parse", "HEAD")
	must(t, proof())
	if !exists(p) || content(t, filepath.Join(p, "feature")) != "published" {
		t.Fatal("planning mutated branch")
	}
}
func TestCloseDependencies(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	item := s.task("1")
	_, e := closeTask(s.workspace("ops"), closeArgs{ID: "1"})
	wantError(t, e, "职责")
	_, e = closeTask(w, closeArgs{ID: "missing"})
	wantError(t, e, "")
	for _, record := range []string{"tasks/other/task.yaml", acceptanceFile, previewFile, endpointsFile, sessionsFile, artifactFile} {
		brokenRecord(t, w, record, func() error { _, e := w.closePlan(item); return e })
	}
	brokenRecord(t, w, previewFile, func() error { _, e := closeTask(w, closeArgs{ID: "1"}); return e })
	for _, bad := range []string{"../bad", "missing"} {
		must(t, w.save(endpointsFile, runtimeStatus{Version: bad}))
		_, e = w.closePlan(item)
		wantError(t, e, "")
	}
	other := task{ID: "other", State: "pending", Depends: []string{"1"}}
	must(t, other.save(w))
	v := version{ID: "v1", Input: composition{Tasks: []inputTask{{ID: "1"}}}}
	must(t, w.save("state/previews/v1.yaml", v))
	must(t, w.save(endpointsFile, runtimeStatus{Version: "v1"}))
	must(t, w.save(previewFile, previewState{Current: &v, Candidate: &v, Pending: &v.Input}))
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{ID: "batch", Version: v}, Queue: []queued{{Request: request{ID: "pending", Task: "1"}}}}))
	must(t, w.save(artifactFile, assets{Items: []artifact{{Task: "1", ID: "proof", Keep: true}}}))
	conflict := dispute{ID: "case-test", State: "pending", Report: conflictArgs{Options: []option{{Task: "1"}}}}
	must(t, conflict.save(w))
	item.State = "creating"
	plan, e := w.closePlan(item)
	must(t, e)
	for _, msg := range []string{"未完成", "依赖任务", "交付冲突", "验收批次", "验收请求", "仍在预览", "候选", "待更新", "运行服务", "成果异常"} {
		if !strings.Contains(strings.Join(plan.Blocked, "\n"), msg) {
			t.Errorf("missing block %s in %v", msg, plan.Blocked)
		}
	}
}
func closeInput(t *testing.T, w *workspace) closeArgs {
	t.Helper()
	p, e := closeTask(w, closeArgs{ID: "1"})
	must(t, e)
	plan := p.(closePlan)
	if len(plan.Blocked) > 0 {
		t.Fatal("unexpected blockers", plan.Blocked)
	}
	return closeArgs{ID: "1", Plan: plan.Plan, Confirm: true, Idle: true, Summary: "verified", Detached: []string{"web"}}
}

func TestRetryTaskRemoval(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	item := s.task("1")
	item.Repos["web"].Attached = true
	must(t, item.save(w))
	s.ok("lead", "task snapshot", Object{"id": "1"})
	p := s.tree("1", "web")
	original := s.file("repos/web")
	a := closeInput(t, w)
	bad := a
	bad.Detached = nil
	_, e := closeTask(w, bad)
	wantError(t, e, "解除工作树")
	brokenRecord(t, w, selectionFile, func() error { _, e := closeTask(w, a); return e })
	for _, file := range []string{selectionFile, "/task.yaml"} {
		_, e = closeTask(rejectRecord(t, w, file, 1), a)
		wantError(t, e, errInterrupted.Error())
	}
	note := s.file(meta + "/tasks/1/result.md")
	must(t, os.MkdirAll(note, 0700))
	_, e = closeTask(w, a)
	wantError(t, e, "")
	must(t, os.Remove(note))
	for _, tc := range []struct {
		file   string
		n      int
		prefix []string
	}{
		{"/retire/", 0, nil}, {"", 2, []string{"status"}}, {"", 1, []string{"worktree", "remove"}},
	} {
		a = closeInput(t, w)
		var v *workspace
		if tc.file != "" {
			v = rejectRecord(t, w, tc.file, 1)
		} else {
			v = rejectGit(t, w, tc.n, tc.prefix...)
		}
		_, e = closeTask(v, a)
		wantError(t, e, "")
		if !exists(p) || gitTest(t, p, "branch", "--show-current") != "feat/1" {
			t.Fatal("lost worktree before preflight finished")
		}
	}
	noop := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return nil, nil }, "worktree", "remove")
	_, e = closeTask(noop, closeInput(t, w))
	wantError(t, e, "工作树仍存在")
	_, e = closeTask(rejectGit(t, w, 1, "worktree", "list"), closeInput(t, w))
	wantError(t, e, errInterrupted.Error())
	if exists(p) {
		t.Fatal("expected partial removal")
	}
	item = s.task("1")
	notClosing := item
	notClosing.State = "developing"
	_, e = w.retirement(notClosing, "web")
	wantError(t, e, "工作树缺失")
	name := "tasks/1/retire/web.yaml"
	brokenRecord(t, w, name, func() error { _, e := w.retirement(item, "web"); return e })
	var prior retire
	must(t, w.read(name, &prior))
	altered := prior
	altered.Head = "different"
	must(t, w.save(name, altered))
	_, e = w.retirement(item, "web")
	wantError(t, e, "归属")
	must(t, w.save(name, prior))
	busy := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte("branch refs/heads/feat/1\x00"), nil }, "worktree", "list")
	_, e = closeTask(busy, closeInput(t, w))
	wantError(t, e, "占用")
	_, e = closeTask(rejectGit(t, w, 1, "update-ref", "-d", "refs/heads/feat/1"), closeInput(t, w))
	wantError(t, e, errInterrupted.Error())
	if gitTest(t, original, "rev-parse", "feat/1") != prior.Head {
		t.Fatal("lost branch after refusal")
	}
	_, e = closeTask(rejectGit(t, w, 1, "update-ref", "-d", "refs/dev-mgmt/snapshots/1"), closeInput(t, w))
	wantError(t, e, errInterrupted.Error())
	_, e = closeTask(rejectRecord(t, w, "/task.yaml", 2), closeInput(t, w))
	wantError(t, e, errInterrupted.Error())
	if s.task("1").Repos["web"].Retired {
		t.Fatal("marked complete without receipt")
	}
	_, e = closeTask(w, closeInput(t, w))
	must(t, e)
	if !s.task("1").Repos["web"].Retired || gitTest(t, original, "for-each-ref", "refs/heads/feat", "refs/dev-mgmt/snapshots") != "" || gitTest(t, original, "branch", "--show-current") != "main" {
		t.Fatal("did not complete bounded removal")
	}
}

func TestInterruptedArchive(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	a := archivedArgs{ID: "1", Receipts: map[string]string{"dev-1": "archive-receipt"}}
	_, e := archivedTask(s.workspace("ops"), a)
	wantError(t, e, "职责")
	_, e = archivedTask(w, archivedArgs{ID: "unknown"})
	wantError(t, e, "")
	_, e = archivedTask(w, a)
	wantError(t, e, "完结流程")
	item := s.task("1")
	item.State = "closing"
	must(t, item.save(w))
	_, e = archivedTask(w, a)
	wantError(t, e, "待回收")
	_, e = closeTask(w, closeInput(t, w))
	must(t, e)
	_, e = archivedTask(w, archivedArgs{ID: "1", Receipts: map[string]string{"dev-1": sampleAssignment + "placeholder"}})
	wantError(t, e, "脱敏")
	archive := "local/archived/1.yaml"
	for _, rec := range []string{archive, previewFile, memoryFile} {
		brokenRecord(t, w, rec, func() error { _, e := archivedTask(w, a); return e })
	}
	for _, rec := range []string{archive, sessionsFile} {
		_, e = archivedTask(rejectRecord(t, w, rec, 1), a)
		wantError(t, e, errInterrupted.Error())
	}
	index, e := w.memoryIndex()
	must(t, e)
	must(t, index.update(w, memory{Fact: fact{ID: "task-1", Scope: "task/1", Text: "retain history"}, State: "active"}))
	must(t, index.update(w, memory{Fact: fact{ID: "project", Scope: "project", Text: "shared"}, State: "active"}))
	_, e = archivedTask(rejectRecord(t, w, memoryFile, 1), a)
	wantError(t, e, errInterrupted.Error())
	s.interrupt("lead", "task archived", Object{"id": "1"}, "tasks/1/task.yaml", 1)
	if s.task("1").State != "closing" {
		t.Fatal("task record changed before checkpoint")
	}
	_, e = archivedTask(w, archivedArgs{ID: "1", Receipts: map[string]string{"dev-1": "different"}})
	wantError(t, e, "回执不一致")
	_, e = archivedTask(rejectRecord(t, w, "/task.yaml", 1), archivedArgs{ID: "1"})
	wantError(t, e, errInterrupted.Error())
	_, e = archivedTask(w, archivedArgs{ID: "1"})
	must(t, e)
	var saved archivedArgs
	must(t, w.read(archive, &saved))
	index, e = w.memoryIndex()
	must(t, e)
	if saved.Receipts["dev-1"] != "archive-receipt" || index.Records["task-1"].State != "archived" || index.Records["project"].State != "active" {
		t.Fatal("lost proof or archived unrelated memory")
	}
	if p, e := w.closePlan(s.task("1")); e != nil || p.State != "closed" {
		t.Fatal("completion did not converge")
	}
}
