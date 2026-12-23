package dm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Kill only the child started by this test, never a PID read from the state
// file. Wait for its real first preview and receipt before terminating it.
func TestWatcherForcedTermination(t *testing.T) {
	const childKey = "DM_WATCH_TEST_ROOT"
	if root := os.Getenv(childKey); root != "" {
		cwd, e := os.Getwd()
		must(t, e)
		if !samePath(cwd, root) || filepath.Base(root) != "project 测试" || os.Getenv("GIT_ALLOW_PROTOCOL") != "file" {
			t.Fatal("not in the test workspace")
		}
		w := sandbox{t, root}.workspace("ops")
		_, e = watchPreview(w, watchArgs{Poll: 60})
		t.Fatalf("watcher exited before termination: %v", e)
	}
	s, _ := instanceLab(t, "web")
	s.create("1", "web")
	task := s.tree("1", "web")
	p := filepath.Join(task, "main.txt")
	write(t, p, "staged")
	gitTest(t, task, "add", "main.txt")
	write(t, p, "first")
	write(t, filepath.Join(task, ".env"), "local test data")
	a := instanceTarget("one", "1")
	a.Watch = true
	applyTargets(s, "start", a)
	w := s.workspace("ops")
	exe, e := os.Executable()
	must(t, e)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, exe, "-test.run=^TestWatcherForcedTermination$")
	child.Dir = s.dir
	child.Env = append(os.Environ(), childKey+"="+s.dir)
	child.Stderr = os.Stderr
	must(t, child.Start())
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	var state watcherState
	for {
		if e = w.read("state/watcher.yaml", &state); e == nil && state.PID == child.Process.Pid && state.ID != "" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("missing watcher receipt: %v", e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	if state.Status == "retry" || content(t, s.file("observed-one-web")) != "first" {
		t.Fatal(state)
	}
	must(t, child.Process.Kill())
	if e = child.Wait(); e == nil || ctx.Err() != nil || child.ProcessState.Success() {
		t.Fatalf("expected killed process: %v", e)
	}
	// A stale stop request must not affect a replacement process.
	_, e = stopWatch(w, byID{ID: state.ID})
	must(t, e)
	write(t, p, "after restart")
	out, e := watchPreview(w, watchArgs{Once: true})
	must(t, e)
	if replacement := out.(watcherState); replacement.ID == state.ID || replacement.Instances["one"] != "updated" {
		t.Fatal(replacement)
	}
	_, e = stopWatch(w, byID{ID: state.ID})
	wantError(t, e, "不匹配")
	if content(t, s.file("observed-one-web")) != "after restart" || exists(s.file("worktrees/preview")) || content(t, p) != "after restart" || gitTest(t, task, "show", ":main.txt") != "staged" || content(t, filepath.Join(task, ".env")) != "local test data" {
		t.Fatal("restarting the watcher lost private or staged edits")
	}
}

func TestWatcherFailureModes(t *testing.T) {
	s := lab(t)
	once := watchArgs{Once: true}
	w := s.workspace("ops")
	_, e := watchPreview(w, once)
	wantError(t, e, "NOT_INITIALIZED")
	s.setup(nil)
	_, e = watchPreview(s.workspace("unknown"), once)
	wantError(t, e, "职责")
	_, e = stopWatch(s.workspace("unknown"), byID{})
	wantError(t, e, "职责")
	_, e = stopWatch(w, byID{})
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	for _, bad := range []watchArgs{{Delay: 10}, {Poll: 3601}} {
		_, e = watchPreview(w, bad)
		wantError(t, e, "delay")
	}
	unlock, e := w.lock("workspace")
	must(t, e)
	v, e := watchPreview(w, once)
	unlock()
	wantError(t, e, "BUSY")
	if retry := v.(watcherState); retry.Status != "retry" || retry.LastError == "" {
		t.Fatal(retry)
	}
	brokenRecord(t, w, "workspace.yaml", func() error { _, e := watchPreview(w, once); return e })
	path := s.file(meta + "/workspace.yaml")
	write(t, path, strings.Replace(content(t, path), "watch_user_saves: true", "watch_user_saves: false", 1))
	_, e = watchPreview(rejectRecord(t, w, "state/watcher.yaml", 1), once)
	wantError(t, e, errInterrupted.Error())
	out, e := watchPreview(w, once)
	must(t, e)
	if x := out.(watcherState); x.Status != "disabled" || x.LastError != "" {
		t.Fatal(x)
	}
}
