package dm

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReusableChecks(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	wt := s.tree("1", "web")
	t.Setenv("CODEX_THREAD_ID", "dev-1")
	cmd := append(childTestArgs(t, "ok"), "do-not-store-this-argument")
	args := []string{"run", "--repo", "web", "--service", "tests", "--check", "smoke", "--toolchain", "go1", "--test-env", "local1", "--sample", "sample.json", "--reuse", "--"}
	test := func(want bool, status string) {
		t.Helper()
		v := invokeRun(t, s, 0, append(args, cmd...)...)["data"].(Object)
		if v["reused"] != want || !want && v["evidence"] != status {
			t.Fatal(v)
		}
	}
	test(false, "unverified")
	write(t, s.file("sample.json"), "first")
	test(false, "passed")
	test(true, "")
	write(t, filepath.Join(wt, "extra"), "u")
	test(false, "passed")
	write(t, filepath.Join(wt, "extra"), "v")
	test(false, "passed")
	gitTest(t, wt, "add", "extra")
	test(false, "passed")
	test(true, "")
	write(t, filepath.Join(wt, "go.sum"), "dependencies")
	test(false, "passed")
	args[8] = "go2"
	test(false, "passed")
	args[10] = "local2"
	test(false, "passed")
	write(t, s.file("sample.json"), "second")
	test(false, "passed")
	t.Setenv("TEST_PROOF_MODE", "redacted-value")
	test(false, "passed")
	test(true, "")
	write(t, s.file("AGENTS.md"), "rule")
	test(false, "passed")
	p := s.file(meta + "/local/checks/1/web/smoke.yaml")
	if v := content(t, p); strings.Contains(v, "redacted-value") || strings.Contains(v, "do-not-store") {
		t.Fatal(v)
	}
	fail := childTestArgs(t, "exit")
	invokeRun(t, s, 7, append(args, fail...)...)
	if !strings.Contains(content(t, p), "failed") {
		t.Fatal("failed receipt missing")
	}
	test(false, "passed")
	cmd = childTestArgs(t, "mutate")
	test(false, "unverified")
	test(false, "unverified")
	gitTest(t, wt, "update-index", "--assume-unchanged", "extra")
	test(false, "unverified")
	invokeRun(t, s, 1, append([]string{"run", "--service", "tests", "--reuse", "--"}, cmd...)...)
	args[12] = "../other"
	invokeRun(t, s, 1, append(args, cmd...)...)
	args[12] = "sample.json"
	t.Setenv("CODEX_THREAD_ID", "lead")
	invokeRun(t, s, 1, append(args, cmd...)...)
}
func TestCheckEvidenceFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("dev-1")
	root := s.tree("1", "web")
	args := childTestArgs(t, "ok")
	opts := runOptions{envArgs: envArgs{Service: "tests"}, check: "one", chain: "v1", testEnv: "local", repo: "web", timeout: time.Minute, argv: args}
	cmd := exec.Command(args[0], args[1:]...)
	scope := runScope{root: root}
	if _, e := w.checkInputs(cmd, opts, runScope{root: s.dir}); e == nil {
		t.Fatal("not a worktree")
	}
	if _, e := w.checkInputs(cmd, opts, scope); e != nil {
		t.Fatal(e)
	}
	// Validate evidence independently of the command-line parser.
	unsafe := opts
	unsafe.samples = []string{"../escaped"}
	if _, e := w.checkInputs(cmd, unsafe, scope); e == nil {
		t.Fatal("sample outside the workspace")
	}
	// A failed log open must invalidate prior success, even before spawn.
	broken := runScope{root: root, checkFile: "local/checks/1/web/one.yaml", env: map[string]string{"DEV_MGMT_LOG_DIR": s.file("missing/logdir")}}
	must(t, w.save(broken.checkFile, checkRecord{Status: "passed", At: now()}))
	if _, exit, err := w.runCheck(context.Background(), cmd, opts, broken); err == nil || exit == 0 || cmd.Process != nil {
		t.Fatal("unexpected spawn after log failure", exit, err)
	}
	var revoked checkRecord
	must(t, w.read(broken.checkFile, &revoked))
	if revoked.Status == "passed" || revoked.Exit == 0 {
		t.Fatal("old success remained reusable")
	}
	cmd.Path = s.file("missing")
	if _, e := w.checkInputs(cmd, opts, scope); e == nil {
		t.Fatal("tool missing")
	}
	if _, e := checkFileHash(s.dir, true); e == nil {
		t.Fatal("directory")
	}
	if h, e := checkFileHash(s.file("not-present"), true); e != nil || h != "missing" {
		t.Fatal(h, e)
	}
	saved := w.saveRecord
	count := 0
	w.saveRecord = func(p string, v any) error {
		count++
		if count == 1 {
			return saved(p, v)
		}
		return errors.New("permission")
	}
	v, code, e := w.run(context.Background(), opts)
	if e == nil || code != 1 || v.(Object)["evidence"] != "not_saved" {
		t.Fatal(v, code, e)
	}
	if _, _, e = w.run(context.Background(), opts); e == nil {
		t.Fatal("cannot stash previous result")
	}
	must(t, os.Mkdir(s.file("testinputs"), 0700))
	cmd.Path = args[0]
	must(t, os.Mkdir(s.file("AGENTS.override.md"), 0700))
	if _, e := w.checkInputs(cmd, opts, scope); e == nil {
		t.Fatal("non-file workspace rules")
	}
	must(t, os.Remove(s.file("AGENTS.override.md")))
	outside := t.TempDir()
	write(t, filepath.Join(outside, "sample.txt"), "external")
	linkDir(t, outside, filepath.Join(root, "outside"))
	opts.samples = []string{w.rel(filepath.Join(root, "outside", "sample.txt"))}
	if _, e := w.checkInputs(cmd, opts, scope); e == nil {
		t.Fatal("unverifiable source")
	}
}
