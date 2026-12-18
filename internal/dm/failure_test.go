package dm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func (s sandbox) workspace(actor string) *workspace {
	s.t.Helper()
	w, err := openWorkspace(s.dir, actor)
	must(s.t, err)
	if w.initialized() {
		must(s.t, w.readConfig())
	}
	return w
}
func (s sandbox) task(id string) task {
	s.t.Helper()
	x, e := s.workspace("lead").task(id)
	must(s.t, e)
	return x
}
func wantError(t *testing.T, err error, fragment string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), fragment) {
		t.Fatalf("want error containing %q, got %v", fragment, err)
	}
}
func (s sandbox) refused(actor, op string, args Object, fragment string) Object {
	s.t.Helper()
	r := s.fail(actor, op, args)
	if !strings.Contains(r["error"].(string), fragment) {
		s.t.Fatalf("%s: want error containing %q, got %v", op, fragment, r)
	}
	return r
}

// Each fault belongs to a copy of one workspace. All other operations keep
// using real Git and real files in the test directory.
var errInterrupted = errors.New("injected interruption")

func rejectRecord(t *testing.T, w *workspace, name string, nth int) *workspace {
	t.Helper()
	v := *w
	v.saveRecord = func(path string, x any) error {
		if strings.Contains(w.rel(path), name) {
			nth--
			if nth == 0 {
				return errInterrupted
			}
		}
		return w.saveRecord(path, x)
	}
	t.Cleanup(func() {
		if nth > 0 {
			t.Errorf("write to %q did not reach interruption point", name)
		}
	})
	return &v
}
func gitArgs(cmd *exec.Cmd) []string {
	args := cmd.Args[1:]
	// Skip the CLI's global options. Match commands and arguments as separate
	// values, including references and file names containing spaces.
	for len(args) > 0 {
		switch args[0] {
		case "--no-pager", "--literal-pathspecs":
			args = args[1:]
		case "-c":
			args = args[2:]
		default:
			return args
		}
	}
	return args
}
func interceptGit(t *testing.T, w *workspace, nth int, run gitOutput, prefix ...string) *workspace {
	t.Helper()
	v := *w
	v.gitOutput = func(cmd *exec.Cmd) ([]byte, error) {
		args := gitArgs(cmd)
		if len(args) >= len(prefix) && slices.Equal(args[:len(prefix)], prefix) {
			nth--
			if nth == 0 {
				return run(cmd)
			}
		}
		return w.gitOutput(cmd)
	}
	t.Cleanup(func() {
		if nth > 0 {
			t.Errorf("git %q did not reach interruption point", prefix)
		}
	})
	return &v
}
func rejectGit(t *testing.T, w *workspace, nth int, prefix ...string) *workspace {
	t.Helper()
	return interceptGit(t, w, nth, func(*exec.Cmd) ([]byte, error) { return nil, errInterrupted }, prefix...)
}

// Use a directory junction on Windows machines without symlink privileges.
func linkDir(t *testing.T, target, path string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	err := os.Symlink(target, path)
	if err == nil {
		return
	}
	if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; New-Item -ItemType Junction -Path $env:DM_LINK -Target $env:DM_TARGET | Out-Null")
	cmd.Env = append(os.Environ(), "DM_LINK="+path, "DM_TARGET="+target)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("junction: %v %s (symlink: %v)", e, out, err)
	}
}
func corruptRecord(t *testing.T, w *workspace, name string) {
	t.Helper()
	p, e := w.db(name)
	must(t, e)
	b, e := os.ReadFile(p)
	if !os.IsNotExist(e) {
		must(t, e)
	}
	t.Cleanup(func() {
		if b == nil {
			must(t, os.Remove(p))
		} else {
			must(t, atomic(p, b))
		}
	})
	write(t, p, "malformed: [")
}
func brokenRecord(t *testing.T, w *workspace, name string, check func() error) {
	t.Helper()
	t.Run("corrupt "+name, func(t *testing.T) {
		corruptRecord(t, w, name)
		wantError(t, check(), "配置")
	})
}
