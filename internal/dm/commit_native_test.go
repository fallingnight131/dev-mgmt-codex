package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Run the same external Git command as a caller, outside the plugin. Only
// this child process receives the reviewed identity and optional index.
func externalCommit(t *testing.T, plan Object) string {
	t.Helper()
	dir := plan["worktree"].(string)
	who := plan["identity"].(Object)
	cmd := exec.Command("git", "commit", "--quiet", "--cleanup=verbatim", "-F", "-")
	cmd.Dir = dir
	cmd.Env = gitEnv()
	if idx := plan["index_file"].(string); idx != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+idx)
	}
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		cmd.Env = append(cmd.Env, "GIT_"+role+"_NAME="+who["name"].(string), "GIT_"+role+"_EMAIL="+who["email"].(string))
	}
	cmd.Stdin = strings.NewReader(plan["message"].(string) + "\n")
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
	return gitTest(t, dir, "rev-parse", "HEAD")
}

func TestNativeCommitHandoff(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	w := s.workspace("dev-1")
	save := func(name, value string) { write(t, filepath.Join(dir, name), value) }
	save("unrelated.txt", "staged elsewhere")
	gitTest(t, dir, "add", "unrelated.txt")
	save("unrelated.txt", "newer in worktree")
	save("new file.txt", "new file")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	idx := gitTest(t, dir, "write-tree")
	review := textCommitReview(t, w, "1", "web", "new file.txt", false)
	in := Object{"id": "1", "repo": "web", "files": []string{"new file.txt"}, "title": "feat(web): 添加文件", "body": "单独交付当前文件。", "verification": "核对文件内容、独立暂存边界", "review": review}
	pluginPlan := s.ok("dev-1", "git commit", in)
	if pluginPlan["executor"] != "plugin" || pluginPlan["native_authorized"] != false {
		t.Fatal(pluginPlan)
	}
	in["executor"] = "native"
	s.refused("dev-1", "git commit", in, "NATIVE_AUTHORIZATION_REQUIRED")
	in["native_authorized"], in["confirm"], in["plan"] = true, true, pluginPlan["plan"]
	s.refused("dev-1", "git commit", in, "PLAN_CHANGED")
	in["confirm"] = false
	plan := s.ok("dev-1", "git commit", in)
	in["confirm"], in["plan"] = true, plan["plan"]
	ready := s.ok("dev-1", "git commit", in)
	if ready["action"] != "run_native_commit" || ready["commit"] != nil || gitTest(t, dir, "rev-parse", "HEAD") != base || gitTest(t, dir, "write-tree") != idx {
		t.Fatal("handoff must not commit or restage")
	}
	s.refused("dev-1", "git commit", in, "NATIVE_COMMIT_PENDING")
	status := Object{"id": "1", "repo": "web"}
	s.refused("lead", "git commit-record", status, "WRITER_MISMATCH")
	if s.ok("dev-1", "git commit-record", status)["head"] != base {
		t.Fatal("unexpected head")
	}
	sha := externalCommit(t, ready)
	rec := nativeRecordArgs{ID: "1", Repo: "web", Commit: sha, Plan: in["plan"].(string), Confirm: true}
	if gitTest(t, dir, "show", "HEAD:new file.txt") != "new file" || gitTest(t, dir, "diff", "--name-only", base, sha) != "new file.txt" {
		t.Fatal("wrong files committed")
	}
	status["plan"], status["confirm"], status["commit"] = rec.Plan, true, sha
	status["cancel"] = true
	s.refused("dev-1", "git commit-record", status, "不能取消")
	delete(status, "cancel")
	// External changes to the real index must never be overwritten.
	save("other.txt", "unrelated later edit")
	gitTest(t, dir, "add", "other.txt")
	s.refused("dev-1", "git commit-record", status, "原暂存区")
	if gitTest(t, dir, "show", ":other.txt") != "unrelated later edit" {
		t.Fatal("external staging lost")
	}
	gitTest(t, dir, "restore", "--staged", "--source="+base, "--", "other.txt")
	_, err := gitCommitRecord(rejectRecord(t, w, "/commits/", 1), rec)
	wantError(t, err, errInterrupted.Error())
	if s.ok("dev-1", "git commit-record", Object{"id": "1", "repo": "web"})["head"] != sha {
		t.Fatal("lost recovery state")
	}
	done := s.ok("dev-1", "git commit-record", status)
	if done["commit"] != sha || done["executor"] != "native" || exists(ready["index_file"].(string)) || gitTest(t, dir, "rev-parse", "HEAD") != sha {
		t.Fatal("incorrect native receipt")
	}
	must(t, w.nativeIdle("1", "web"))
	if gitTest(t, dir, "show", ":unrelated.txt") != "staged elsewhere" || gitTest(t, dir, "diff", "--cached", "--name-only") != "unrelated.txt" || content(t, filepath.Join(dir, "unrelated.txt")) != "newer in worktree" {
		t.Fatal("unrelated staging lost")
	}
	// A second explicit group can use the real index without including its
	// unstaged counterpart. No subsequent group inherits the first plan.
	delete(in, "files")
	in["staged"], in["confirm"] = true, false
	in["review"] = textCommitReview(t, w, "1", "web", "unrelated.txt", true)
	in["plan"] = s.ok("dev-1", "git commit", in)["plan"]
	in["confirm"] = true
	ready = s.ok("dev-1", "git commit", in)
	if ready["index_file"] != "" || ready["plan"] == rec.Plan {
		t.Fatal(ready)
	}
	sha = externalCommit(t, ready)
	status["plan"], status["commit"] = in["plan"], sha
	s.ok("dev-1", "git commit-record", status)
	if gitTest(t, dir, "show", "HEAD:unrelated.txt") != "staged elsewhere" || content(t, filepath.Join(dir, "unrelated.txt")) != "newer in worktree" || gitTest(t, dir, "diff", "--cached", "--name-only") != "" {
		t.Fatal("partial staging lost")
	}
}

func TestNativeInterruptionAndCancel(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	w := s.workspace("dev-1")
	in := commitRequest()
	write(t, filepath.Join(dir, "main.txt"), "uncommitted")
	in.Executor, in.NativeAuthorized = "native", true
	in.Review = textCommitReview(t, w, "1", "web", "main.txt", false)
	first, e := gitCommit(w, in)
	must(t, e)
	in.Plan, in.Confirm = first.(Object)["plan"].(string), true
	parse := nativeRecordArgs{ID: "1", Repo: "web", Confirm: true}
	_, e = gitCommitRecord(w, parse)
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	_, e = gitCommit(rejectRecord(t, w, "native-commits", 1), in)
	wantError(t, e, errInterrupted.Error())
	must(t, w.nativeIdle("1", "web"))
	got, e := gitCommit(w, in)
	must(t, e)
	idx := got.(Object)["index_file"].(string)
	_, e = gitCommitRecord(w, parse)
	wantError(t, e, "PLAN_CHANGED")
	parse.Plan = in.Plan
	_, e = gitCommitRecord(w, parse)
	wantError(t, e, "完整提交号")
	_, e = gitCommitRecord(rejectGit(t, w, 1, "rev-parse", "--quiet"), parse)
	wantError(t, e, errInterrupted.Error())
	_, e = gitCommitRecord(rejectGit(t, w, 1, "ls-files", "-u"), parse)
	wantError(t, e, errInterrupted.Error())
	_, e = gitCommitRecord(w, nativeRecordArgs{ID: "invalid"})
	wantError(t, e, "")
	var p commitPlan
	file := nativeState("1", "web")
	must(t, w.read(file, &p))
	damaged := p
	damaged.Files = []string{"other.txt"}
	must(t, w.save(file, damaged))
	_, e = gitCommitRecord(w, parse)
	wantError(t, e, "交接记录")
	must(t, w.save(file, p))
	_, e = p.handoff(w, at(dir), p.report())
	wantError(t, e, "已存在")
	wantError(t, w.rotationRecovery("1", "web"), "NATIVE_COMMIT_PENDING")
	task := s.task("1")
	_, e = w.retirement(task, "web")
	wantError(t, e, "NATIVE_COMMIT_PENDING")
	_, e = progress(s.workspace("lead"), progressArgs{ID: task.ID, Revision: task.Rev, State: "paused", Summary: "暂缓手头工作"})
	wantError(t, e, "NATIVE_COMMIT_PENDING")
	parse.Cancel = true
	_, e = gitCommitRecord(w, parse)
	must(t, e)
	if exists(idx) || content(t, filepath.Join(dir, "main.txt")) != "uncommitted" || gitTest(t, dir, "rev-parse", "HEAD") != p.Base {
		t.Fatal("cancel modified data")
	}
	must(t, w.nativeIdle("1", "web"))
	_, e = p.handoff(w, rejectGit(t, w, 1, "read-tree").git(dir), p.report())
	wantError(t, e, errInterrupted.Error())
	wantError(t, w.nativeIdle("1", "web"), "NATIVE_COMMIT_PENDING")
	_, e = gitCommitRecord(w, parse)
	must(t, e)
	must(t, w.nativeIdle("1", "web"))
	// Independently verify the receipt against Git, including the message
	// when the submitted tree, identity and parent are all correct.
	ready := p.report()
	ready["identity"] = Object{"name": p.Identity.Name, "email": p.Identity.Email}
	ready["worktree"], ready["index_file"], ready["message"] = dir, "", "different message"
	gitTest(t, dir, "add", "main.txt")
	sha := externalCommit(t, ready)
	_, e = p.record(w, task, at(dir), sha, p.report())
	wantError(t, e, "提交说明")
	p.Identity.Name = "Someone Else"
	_, e = p.record(w, task, at(dir), sha, p.report())
	wantError(t, e, "实际身份")
	p.Identity.Name = ready["identity"].(Object)["name"].(string)
	p.Base = sha
	_, e = p.record(w, task, at(dir), sha, p.report())
	wantError(t, e, "父提交")
}
