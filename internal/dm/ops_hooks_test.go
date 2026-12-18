package dm

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestBoundedOutput(t *testing.T) {
	var buf bounded
	// Force the same io.Copy path used for child-process pipes.
	src := struct{ io.Reader }{strings.NewReader(strings.Repeat("a", 128<<10))}
	n, e := io.Copy(&buf, src)
	must(t, e)
	if n != 128<<10 {
		t.Fatal("unexpected output length", n)
	}
	_, e = io.Copy(&buf, struct{ io.Reader }{strings.NewReader("a")})
	wantError(t, e, "输出过长")
	if buf.buf.Len() != 128<<10 {
		t.Fatal("accepted over-limit bytes")
	}
}
func TestHookBoundaries(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	setupOps(s)
	w := s.workspace("ops")
	spec, _, e := w.trusted("")
	must(t, e)
	scenario := s.file("scenario")
	set := func(name string) { write(t, scenario, name) }
	for _, tt := range []struct{ name, reason string }{
		{"bad schema", "约定 JSON"}, {"no json", "约定 JSON"}, {"oversize", "执行失败"}, {"invalid url", "入口"}, {"missing resource", "资源标识"}, {"probe fails", "执行失败"}, {"slow", "执行失败"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			set(tt.name)
			if tt.name == "slow" {
				v := spec.Services["web"]
				defer func() { spec.Services["web"] = v }()
				slow := v
				slow.Timeout = 1
				spec.Services["web"] = slow
			}
			p, e := w.probe(spec, "web")
			wantError(t, e, tt.reason)
			if strings.Contains(e.Error(), "private failure") || p != (probe{}) {
				t.Fatal("hook error exposed output")
			}
		})
	}
	set("refuse lease")
	wantError(t, w.lease(spec, "server", "acquire", "key"), "拒绝")
	set("")
	wantError(t, w.leases(spec, []string{"server", "missing"}, "acquire", "release", "key"), "缺少")
	if exists(s.file("lock")) {
		t.Fatal("partial lease not undone")
	}
	must(t, w.lease(spec, "server", "pin", "other"))
	wantError(t, w.lease(spec, "server", "unpin", "wrong"), "执行失败")
	if content(t, s.file("lock")) != "other" {
		t.Fatal("stole someone else's lease")
	}
	must(t, w.lease(spec, "server", "unpin", "other"))
	hook := hookInput{Action: "probe", Service: "web"}
	hook.Credential = make(chan int)
	wantError(t, w.hook(spec, hook, nil), "输入无效")
	hook.Credential = nil
	b := spec.Placements["web"]
	b.Credential = "dev.test"
	spec.Placements["web"] = b
	_, e = w.probe(spec, "web")
	wantError(t, e, "尚未启用")
	w.Config.Secrets.Enabled = true
	t.Setenv("DM_TEST_PRIVATE", "sensitive-environment-value")
	for _, value := range []any{"secret-fixture", "v\"abc<xyz>&\nz", "短", 18237, Object{"nested": []any{42, "nested-value"}}} {
		_, e = w.credential(b.Credential, &secretArgs{Value: value, Replace: true})
		must(t, e)
		set("filtered env")
		_, e = w.probe(spec, "web")
		must(t, e)
		set("leaked")
		var target probe
		wantError(t, w.hook(spec, hook, &target), "凭据")
		if target != (probe{}) {
			t.Fatal("rejected output populated destination")
		}
		p, e := w.probe(spec, "web")
		wantError(t, e, "凭据")
		if p != (probe{}) {
			t.Fatal("echoed credential escaped")
		}
	}
	b.Credential = ""
	spec.Placements["web"] = b
	svc := spec.Services["web"]
	svc.Actions["probe"] = []string{"../outside"}
	wantError(t, w.hook(spec, hook, nil), "路径")
	svc.Actions["probe"] = []string{"unknown"}
	wantError(t, w.hook(spec, hook, nil), "内容已变化")
	for _, name := range []string{"test.sh", "test.ps1", "test.cmd", "test.bat"} {
		p := s.file(meta + "/operations/scripts/" + name)
		write(t, p, "exit 0\n")
		spec.Scripts[name], e = sumFile(p)
		must(t, e)
		svc.Actions["probe"] = []string{name}
		e = w.hook(spec, hook, nil)
		switch name {
		case "test.cmd", "test.bat":
			wantError(t, e, "避免命令行展开")
		default:
			program := "sh"
			if name == "test.ps1" {
				program = "pwsh"
			}
			if _, lookup := exec.LookPath(program); lookup != nil {
				wantError(t, e, "执行失败")
			} else {
				must(t, e)
			}
			must(t, os.WriteFile(p, []byte("exit 1\n"), 0600))
			wantError(t, w.hook(spec, hook, nil), "内容已变化")
		}
	}
}

func TestHookDecoding(t *testing.T) {
	wantError(t, checkHookReply([]byte("{\"v\":\""+sampleAssignment+"fixture-value\"}"), nil), "凭据")
	wantError(t, checkHookReply([]byte("{\"v\":\"\\u0061bcde\"}"), "abcde"), "凭据")
	must(t, checkHookReply([]byte("{\"ok\":true}"), nil))
}
