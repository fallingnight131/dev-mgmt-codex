package dm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Re-enter the test executable directly, without relying on a POSIX shell.
func TestRunChild(t *testing.T) {
	if os.Getenv("DM_CHILD_TEST") != "yes" {
		return
	}
	root := os.Getenv("DEV_MGMT_ROOT")
	if root == "" {
		os.Exit(31)
	}
	switch os.Args[3] {
	case "exit":
		fmt.Fprint(os.Stdout, "正常输出🔧\npass", "word=x\ncomplete")
		fmt.Fprintln(os.Stderr, "error")
		os.Exit(7)
	case "work":
		cwd, e := os.Getwd()
		if e != nil || cwd != os.Getenv("PWD") || os.Getenv("GIT_DIR") != "" || os.Getenv("DEV_MGMT_FAKE") != "" || os.Getenv("DOCKER_CONTEXT") != "existing" {
			os.Exit(32)
		}
		if os.TempDir() != os.Getenv("GOTMPDIR") || os.Getenv("npm_config_cache") != filepath.Join(root, meta, "cache/packages/npm") {
			os.Exit(33)
		}
		must(t, os.WriteFile(filepath.Join(os.TempDir(), "tmp"), []byte("tmp"), 0600))
		must(t, os.WriteFile(filepath.Join(os.Getenv("DEV_MGMT_DATA_DIR"), "state"), []byte("ok"), 0600))
		fmt.Println(strings.Join(os.Args[4:], " "))
	case "mutate":
		must(t, os.WriteFile("drift.txt", []byte(time.Now().String()), 0600))
	case "wait":
		child := exec.Command(os.Args[0], os.Args[1], "--", "grandchild")
		must(t, child.Start())
		time.Sleep(30 * time.Second)
	case "grandchild":
		must(t, os.WriteFile(filepath.Join(root, "ready"), []byte("ready"), 0600))
		time.Sleep(700 * time.Millisecond)
		must(t, os.WriteFile(filepath.Join(root, "orphan"), []byte("!"), 0600))
	}
}

func childTestArgs(t *testing.T, op string) []string {
	p, e := os.Executable()
	must(t, e)
	t.Setenv("DM_CHILD_TEST", "yes")
	return []string{p, "-test.run=^TestRunChild$", "--", op}
}

func invokeRun(t *testing.T, s sandbox, expect int, args ...string) Object {
	t.Helper()
	var out bytes.Buffer
	code := Main(append([]string{"--root", s.dir}, args...), nil, &out)
	var resp Object
	must(t, json.Unmarshal(out.Bytes(), &resp))
	if code != expect || resp["ok"] != (expect == 0) {
		t.Fatalf("exit %d expected %d %s", code, expect, &out)
	}
	return resp
}

func TestRunCLI(t *testing.T) {
	s := lab(t)
	invokeRun(t, s, 0, "run", "--help")
	for _, args := range [][]string{nil, {"--"}, {"--session", "lead", "--", "go"}, {"--service", "../unsafe", "--", "go"}, {"--service", "web", "--timeout", "0", "--", "go"}, {"--service", "web", "go"}, {"--secret", "key", "--", "go"}} {
		invokeRun(t, s, 1, append([]string{"run"}, args...)...)
	}
	invokeRun(t, s, 1, "run", "--service", "web", "--", "go")
	if exists(s.file(meta)) {
		t.Fatal("created workspace")
	}
	s.setup(nil)
	t.Setenv("CODEX_THREAD_ID", "lead")
	for _, args := range [][]string{{"--session", "other"}, {"--repo", "web"}, {"--task", "A"}, {"--cwd", "repos"}, {"--cwd", "../other"}, {"--cwd", "missing"}, {"--profile", "../../bad"}, {"--instance", "../escape"}, {"--cwd", "worktrees/tasks"}} {
		invokeRun(t, s, 1, append(append([]string{"run", "--service", "web"}, args...), "--", "go")...)
	}
	invokeRun(t, s, 1, "run", "--service", "web", "--", "no-such-executable-xyz")
	invokeRun(t, s, 1, "run", "--service", "web", "--", "../abc")
	invokeRun(t, s, 1, "run", "--service", "web", "--", "./missing")
	a := append([]string{"run", "--service", "api", "--"}, childTestArgs(t, "exit")...)
	result := invokeRun(t, s, 7, a...)
	d := result["data"].(Object)
	log := func(name string) string { return content(t, s.file(d[name+"_logs"].([]any)[0].(string))) }
	if d["cwd"] != "." || d["exit_code"] != float64(7) || d["timed_out"] != false || log("stdout") != "正常输出🔧\n[已隐藏敏感输出]\ncomplete\n" || log("stderr") != "error\n" || strings.Contains(fmt.Sprint(result), "password=x") {
		t.Fatal(result, log("stdout"))
	}
	if exists(s.file("Web-cache.out.log")) {
		t.Fatal("scattered logs")
	}
	w := s.workspace("lead")
	must(t, w.runIdle("lead"))
	if runIndex([]string{"--session", "run", "status"}) != -1 {
		t.Fatal("consumed session ID")
	}
}

func TestRunTaskBoundaries(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1001", "web", "api")
	actor := "dev-1001"
	s.bind("another", "1001")
	w := s.workspace(actor)
	for _, args := range [][]string{{}, {"--task", "wrong"}, {"--repo", "missing"}, {"--repo", "api", "--cwd", "../web"}} {
		invokeRun(t, s, 1, append(append([]string{"--session", actor, "run", "--service", "web"}, args...), "--", "go")...)
	}
	invokeRun(t, s, 1, "--session", "another", "run", "--repo", "web", "--service", "web", "--", "go")
	base := s.tree("1001", "web")
	must(t, os.Mkdir(filepath.Join(base, "前端"), 0700))
	linkDir(t, t.TempDir(), filepath.Join(base, "outside"))
	invokeRun(t, s, 1, "--session", actor, "run", "--repo", "web", "--cwd", "outside", "--service", "web", "--", "go")
	t.Setenv("DEV_MGMT_FAKE", "not an overlay")
	t.Setenv("DOCKER_CONTEXT", "existing")
	t.Setenv("npm_config_cache", "outside")
	t.Setenv("GIT_DIR", t.TempDir())
	a := append([]string{"--session", actor, "run", "--service", "web", "--task", "1001", "--repo", "web", "--cwd", "前端", "--"}, childTestArgs(t, "work")...)
	a = append(a, "--version", "--root", "child", "two words", "literal&value")
	d := invokeRun(t, s, 0, a...)["data"].(Object)
	log := d["stdout_logs"].([]any)[0].(string)
	if d["cwd"] != "worktrees/tasks/1001/web/前端" || !strings.HasPrefix(log, meta+"/local/logs/instances/task-1001/local/web/") || !strings.Contains(content(t, s.file(log)), "--version --root child two words literal&value") {
		t.Fatal(d)
	}
	for _, p := range []string{"cache/tmp/instances/task-1001/local/web/tmp", "local/data/instances/task-1001/local/web/state"} {
		if !exists(s.file(meta + "/" + p)) {
			t.Fatal(p)
		}
	}
	hold, e := w.lock(runLease(actor))
	must(t, e)
	defer hold()
	if w.runIdle(actor) == nil || w.rotationSafety(session{ID: actor}) == nil {
		t.Fatal("active process not protected")
	}
	task, e := w.task("1001")
	must(t, e)
	if _, e = w.checkout(task, "web", true); e == nil {
		t.Fatal("unchecked writer")
	}
	plan, e := w.closePlan(task)
	must(t, e)
	if !strings.Contains(fmt.Sprint(plan.Blocked), "RUN_ACTIVE") {
		t.Fatal(plan)
	}
	s.fail("lead", "task handoff", Object{"id": "1001", "revision": task.Rev, "owners": Object{"web": "another"}, "confirm": true})
}

func TestRunCancellation(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	r := runOptions{envArgs: envArgs{Service: "fast", Instance: "a"}, argv: childTestArgs(t, "wait"), timeout: time.Nanosecond}
	d, code, e := w.run(context.Background(), r)
	if code != 124 || e == nil || d.(Object)["timed_out"] != true {
		t.Fatal(d, code, e)
	}
	r.timeout = 20 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		d, code, e := w.run(ctx, r)
		if code != 130 || e == nil || d.(Object)["interrupted"] != true {
			done <- fmt.Errorf("cancel: %v %v %v", code, e, d)
			return
		}
		done <- nil
	}()
	deadline := time.Now().Add(12 * time.Second)
	for !exists(s.file("ready")) {
		select {
		case e := <-done:
			t.Fatal(e)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.ok("ops", "ops route", Object{"request": "启动"})
	s.ok("lead", "status brief", nil)
	s.fail("other", "session transfer", Object{"confirm": true, "previous": "lead", "evidence": "verified"})
	s.fail("lead", "session bind", Object{"replace": "lead", "confirm": true, "session": Object{"role": "primary", "id": "next"}})
	if _, _, e = w.run(context.Background(), r); e == nil || !strings.Contains(e.Error(), "BUSY") {
		t.Fatal(e)
	}
	cancel()
	must(t, <-done)
	must(t, w.runIdle("lead"))
	time.Sleep(820 * time.Millisecond)
	if exists(s.file("orphan")) {
		t.Fatal("orphan survived")
	}
}

func TestRunLogRotation(t *testing.T) {
	s := lab(t)
	w, e := openWorkspace(s.dir, "me")
	must(t, e)
	logs, e := openRunLogs(w.Root)
	must(t, e)
	l := logs[0]
	l.limit = 5
	n, e := l.Write([]byte("abc\ndef\nghi\njkl\nmno\n"))
	must(t, e)
	if n != 20 || l.rotations != 4 {
		t.Fatal(n, l.rotations)
	}
	must(t, l.finish())
	var all string
	for _, p := range l.paths(w) {
		all += content(t, s.file(p))
	}
	if all != "ghi\njkl\nmno\n" {
		t.Fatal(all)
	}
	l = logs[1]
	for _, v := range []string{"pa", "ssword=1\nAuthorization: Bear" + "er value\nurl: postgres://user:pass@test\n-----BEGIN PRI" + "VATE KEY-----\nabc\n-----END PRIVATE KEY-----\n", strings.Repeat("x", runLineSize+1), "suffix\nvisible\n\x1b[31msecret=x\n"} {
		_, e = l.Write([]byte(v))
		must(t, e)
	}
	must(t, l.finish())
	got := content(t, s.file(l.paths(w)[0]))
	if strings.Count(got, "已隐藏") != 7 || !strings.Contains(got, "已省略过长行]\nvisible") || strings.Contains(got, "suffix") {
		t.Fatal(got)
	}
	if _, e := openRunLogs(s.file("missing")); e == nil {
		t.Fatal("invalid directory")
	}
	logs, e = openRunLogs(w.Root)
	must(t, e)
	l = logs[0]
	must(t, l.files[0].Close())
	_, e = l.Write([]byte("test\n"))
	must(t, e)
	if e = l.finish(); !errors.Is(e, os.ErrClosed) {
		t.Fatal(e)
	}
	must(t, logs[1].finish())
}

func TestRunProtectionAndFaults(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	if runIndex(nil) != -1 {
		t.Fatal("no command")
	}
	invokeRun(t, s, 1, "--session", "bad/actor", "run", "--service", "web", "--", "go")
	opts := runOptions{envArgs: envArgs{Service: "web"}, argv: childTestArgs(t, "ok"), timeout: 10 * time.Second}
	fail := func() error {
		r, e := w.reserveRun(opts)
		if e == nil {
			r.release()
			t.Fatal("permitted unsafe execution")
		}
		return e
	}
	unlock, e := w.lock("workspace")
	must(t, e)
	wantError(t, fail(), "BUSY")
	unlock()
	for _, file := range []string{sessionsFile, "workspace.yaml", "repositories.yaml", rotationsFile} {
		brokenRecord(t, w, file, fail)
	}
	must(t, w.save(rootCheckpoint, rootChange{State: "moving"}))
	wantError(t, fail(), "ROOT_RECOVERY_REQUIRED")
	must(t, w.save(rootCheckpoint, rootChange{}))
	must(t, w.save(rotationsFile, rotationBook{"r": {ID: "r", Source: session{ID: "lead"}, Stage: "prepared", Revision: 1}}))
	wantError(t, fail(), "ROTATION_READ_ONLY")
	must(t, w.save(rotationsFile, rotationBook{}))
	c := catalog{Repos: map[string]repository{"r": {Path: "legacy"}}, References: map[string]reference{"docs": {Path: "old"}}}
	must(t, w.save("repositories.yaml", c))
	opts.cwd = "legacy/unsafe"
	wantError(t, fail(), "原仓库")
	opts.cwd = "old"
	wantError(t, fail(), "只读")
	opts.cwd = ""
	if _, e = w.runDir(session{Role: "development", Task: "nonexistent"}, opts); e == nil {
		t.Fatal("missing task")
	}
	linkDir(t, t.TempDir(), s.file(meta+"/state/"+runLease("alias")+".lock"))
	if w.runIdle("alias") == nil {
		t.Fatal("linked lock")
	}

	logs, e := openRunLogs(w.Root)
	must(t, e)
	must(t, logs[0].files[0].Close())
	cmd, e := childCommand(opts.argv, w.Root)
	must(t, e)
	cmd.Dir = w.Root
	cmd.Env = append(os.Environ(), "DEV_MGMT_ROOT="+w.Root)
	if _, code, e := w.executeChild(context.Background(), cmd, opts.timeout, logs); code != 1 || e == nil || !strings.Contains(e.Error(), "日志") {
		t.Fatal(code, e)
	}
	if _, e = createLogPair(s.file("first"), s.file("missing/err")); e == nil {
		t.Fatal("partial logs")
	}
	// Occupied names must be preserved even if opening the other stream worked.
	write(t, s.file("other.1.log"), "original")
	if _, e = createLogPair(s.file("second"), s.file("other")); e == nil || content(t, s.file("other.1.log")) != "original" {
		t.Fatal("existing log replaced")
	}
	logs, e = openRunLogs(w.Root)
	must(t, e)
	l := logs[0]
	for i := 1; i < runSegments; i++ {
		must(t, l.segment())
	}
	must(t, l.files[0].Close())
	if e = l.segment(); e == nil {
		t.Fatal("closed segment")
	}
	_ = l.finish()
	must(t, logs[1].finish())
}

func TestRunIdleParking(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("42", "web")
	w := s.workspace("dev-42")
	opts := runOptions{envArgs: envArgs{Service: "cmd"}, argv: childTestArgs(t, "ok"), timeout: 10 * time.Second}
	data, code, e := w.run(context.Background(), opts)
	must(t, e)
	if code != 0 || data.(Object)["cwd"] != "worktrees/tasks/42/web" {
		t.Fatal(data)
	}
	item, e := w.task("42")
	must(t, e)
	item.State = "paused"
	must(t, item.save(w))
	unlock, e := w.lock(runLease(w.Actor))
	must(t, e)
	defer unlock()
	fail := s.fail("lead", "task park", Object{"id": "42", "repo": "web", "revision": item.Rev, "confirm": true})
	if !strings.Contains(fail["error"].(string), "RUN_ACTIVE") {
		t.Fatal(fail)
	}
}
