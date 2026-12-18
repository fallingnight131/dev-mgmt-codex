package dm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func TestPrivateWriteFailure(t *testing.T) {
	for _, dir := range []bool{false, true} {
		t.Run(fmt.Sprintf("permission failure dir=%t", dir), func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "private.json")
			write(t, p, "original")
			err := savePrivate(p, []byte("new"), func(path string, isDir bool) error {
				if path == p {
					t.Fatal("permission check too late")
				}
				if isDir == dir {
					return errInterrupted
				}
				return nil
			})
			wantError(t, err, "权限")
			entries, e := os.ReadDir(filepath.Dir(p))
			must(t, e)
			if content(t, p) != "original" || len(entries) != 1 {
				t.Fatal("partial private write or lost credential")
			}
		})
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "blocked"), "sentinel")
	wantError(t, savePrivate(filepath.Join(dir, "blocked", "x"), nil, privateAccess), "")
	if content(t, filepath.Join(dir, "blocked")) != "sentinel" {
		t.Fatal("overwrote file blocking secret folder")
	}
}
func TestCredentialBoundaries(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("ops")
	w.Config.Secrets.Enabled = true
	const placeholder = "private-fixture-marker"
	const ref = "server.db.pin"
	in := secretArgs{Ref: ref, Value: placeholder, Confirm: true}
	for _, name := range []string{"a", "server..foo", "../../x", "a.b.c.d.e.f.g.h.i", "dev.bad/path"} {
		_, e := w.credential(name, &in)
		wantError(t, e, "凭据引用")
	}
	_, e := w.credential("server.undefined", nil)
	wantError(t, e, "尚未设置")
	for _, v := range []any{nil, "", make(chan int)} {
		bad := in
		bad.Value = v
		_, e = w.credential(ref, &bad)
		wantError(t, e, "凭据")
	}
	_, e = putSecret(w, secretArgs{Ref: ref})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	s.fail("other", "secret put", Object{"ref": ref, "value": placeholder, "confirm": true})
	s.fail("other", "secret check", Object{"ref": ref})
	home := s.file(meta + "/local/secrets")
	other := t.TempDir()
	linkDir(t, other, filepath.Join(home, "link.json"))
	_, e = w.credential("link.key", &in)
	wantError(t, e, "链接")
	if items, e := os.ReadDir(other); e != nil || len(items) > 0 {
		t.Fatal("escaped credentials directory")
	}
	must(t, os.MkdirAll(filepath.Join(home, "wrong.json"), 0700))
	_, e = w.credential("wrong.key", &in)
	wantError(t, e, "无法打开")
	p := filepath.Join(home, "server.json")
	write(t, p, placeholder)
	_, e = putSecret(w, in)
	wantError(t, e, "已隐藏")
	if strings.Contains(e.Error(), placeholder) || content(t, p) != placeholder {
		t.Fatal("disclosed or replaced invalid input")
	}

	// A root Git checkout must ignore the credential path even on first use.
	gitTest(t, s.dir, "init", "-q", "-b", "main")
	ignore := s.file(meta + "/.gitignore")
	write(t, ignore, "")
	write(t, p, "{}")
	_, e = putSecret(w, in)
	wantError(t, e, "忽略规则")
	write(t, ignore, "local/\n")
	got, e := putSecret(w, in)
	must(t, e)
	if strings.Contains(fmt.Sprint(got), placeholder) || gitTest(t, s.dir, "ls-files", "--others", "--exclude-standard", "--", w.rel(p)) != "" {
		t.Fatal("credential visible to git or CLI")
	}
	gitTest(t, s.dir, "add", "-f", "--", w.rel(p))
	in.Replace = true
	in.Value = "replacement"
	_, e = putSecret(w, in)
	wantError(t, e, "Git 跟踪")
	if value, e := w.credential(ref, nil); e != nil || value != placeholder {
		t.Fatal("overwrote tracked credential")
	}
}
func TestAtomicBoundaries(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	p := s.file("sentinel")
	write(t, p, "before")
	bad := filepath.Join(p, "child")
	wantError(t, atomic(bad, nil), "")
	wantError(t, atomic(s.dir, []byte("new")), "")
	wantError(t, seed(s.dir, nil), "非普通文件")
	wantError(t, seed("\x00", nil), "")
	_, e := acquire(bad)
	wantError(t, e, "")
	_, e = acquire(s.dir)
	wantError(t, e, "")
	for _, path := range []string{s.dir, s.file("missing")} {
		_, e = sumFile(path)
		wantError(t, e, "")
	}
	for _, path := range []string{s.file("missing"), p, filepath.VolumeName(s.dir) + string(os.PathSeparator)} {
		_, e = openWorkspace(path, "lead")
		wantError(t, e, "")
	}
	_, e = openWorkspace(s.dir, "../other")
	wantError(t, e, "")
	linkDir(t, t.TempDir(), s.file("link"))
	for _, rel := range []string{"../bad", "link/out", ".git/config", "a/./b", "a//b", "a/../b", "x.", "x\u0000"} {
		_, e = w.path(rel)
		wantError(t, e, "")
	}
	_, e = w.lock("../invalid")
	wantError(t, e, "")
	wantError(t, w.save("../outside", nil), "")
	wantError(t, w.read("../outside", nil), "")
	wantError(t, w.write("../outside", "x"), "")
	if content(t, p) != "before" {
		t.Fatal("sentinel changed")
	}
}
func TestCLIInputAndIsolation(t *testing.T) {
	s := lab(t)
	t.Chdir(s.dir)
	t.Setenv("CODEX_THREAD_ID", "lead")
	if _, registered := actions["install"]; registered {
		t.Fatal("Codex owns plugin installation")
	}
	var output bytes.Buffer
	for _, arg := range []string{"--help", "--version", "-h", "version"} {
		output.Reset()
		if Main([]string{arg}, nil, &output) != 0 || !json.Valid(output.Bytes()) {
			t.Fatalf("%s: %s", arg, &output)
		}
	}
	reader, writer := io.Pipe()
	must(t, reader.CloseWithError(errInterrupted))
	defer writer.Close()
	if Main([]string{"version"}, nil, writer) == 0 {
		t.Fatal("failed output acknowledged")
	}
	for _, args := range [][]string{{"--root"}, {"--root", "missing", "doctor"}, {"--input", "missing"}, {"--json", "{}", "--input", "-"}, {"--json", "{}", "typo"}, {"status"}, {"init", "plan", "--json", "null"}, {"init", "plan", "--json", "{}{}"}, {"init", "plan", "--json", "{\"x\":1}"}} {
		if _, e := execute(args, nil); e == nil {
			t.Fatalf("invalid request accepted: %s", args)
		}
	}
	_, e := execute([]string{"--input", "-"}, iotest.ErrReader(errInterrupted))
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	_, e = execute([]string{"--input", "-"}, io.LimitReader(strings.NewReader(strings.Repeat("a", 8<<20+2)), 8<<20+1))
	wantError(t, e, "8 MiB")
	write(t, s.file("body.json"), "\ufeff{}")
	_, e = execute([]string{"--input", "body.json", "init", "plan"}, nil)
	must(t, e)
	if s.ok("lead", "doctor", nil)["initialized"] != false {
		t.Fatal("probe wrote data")
	}
	s.setup(nil)
	t.Chdir(s.file("docs/research"))
	r, e := execute([]string{"status"}, nil)
	must(t, e)
	if !samePath(s.dir, r.(Object)["root"].(string)) || r.(Object)["session"] != "lead" {
		t.Fatal("missed ancestor project")
	}
	config := s.file(meta + "/workspace.yaml")
	for _, raw := range []string{"bad: [", "version: 2", "git:\n  sync_strategy: destroy"} {
		write(t, config, raw)
		s.fail("lead", "status", nil)
		s.fail("lead", "doctor", nil)
	}
	write(t, config, string(defaults))
	_, e = execute([]string{"doctor"}, nil)
	must(t, e)
}
