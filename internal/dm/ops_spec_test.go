package dm

import (
	"os"
	"slices"
	"testing"
)

// A small declarative catalog exercises validation without starting a service.
func writeOpsConfig(t *testing.T, w *workspace, x opsSpec) {
	t.Helper()
	must(t, w.save("services.yaml", Object{"services": x.Services}))
	must(t, w.save("environments.yaml", Object{"environments": x.Hosts}))
	must(t, w.save("operations/profiles/local.yaml", Object{"services": x.Placements}))
}
func TestServiceCatalog(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("ops")
	script := s.file(meta + "/operations/scripts/inspect.sh")
	write(t, script, "exit 0\n")
	write(t, s.file(meta+"/operations/scripts/unsafe.ps1"), sampleAssignment+"dummy-literal")
	check := commands{"probe": {"inspect.sh"}}
	db := service{Actions: check}
	for _, tt := range []struct {
		name, reason string
		alter        func(*service, *placement, *environment)
	}{
		{"bad host", "无效 ID", func(_ *service, b *placement, _ *environment) { b.Host = "../server" }},
		{"unknown target", "环境归属", func(_ *service, b *placement, _ *environment) { b.Host = "other" }},
		{"production", "环境归属", func(_ *service, _ *placement, h *environment) { h.Kind = "production" }},
		{"missing address", "目标地址", func(_ *service, _ *placement, h *environment) { h.Kind = "private" }},
		{"bad port", "端口", func(_ *service, b *placement, _ *environment) { b.Port = 65536 }},
		{"bad source", "来源", func(_ *service, b *placement, _ *environment) { b.Source = "unverified" }},
		{"unknown strategy", "更新方式", func(v *service, _ *placement, _ *environment) { v.Update = "none" }},
		{"empty build", "构建输入", func(v *service, _ *placement, _ *environment) { v.Build = nil }},
		{"replacing external", "只允许复用", func(_ *service, b *placement, _ *environment) { b.Source = "existing" }},
		{"timeout", "超时", func(v *service, _ *placement, _ *environment) { v.Timeout = 7201 }},
		{"unexpected action", "脚本名", func(v *service, _ *placement, _ *environment) { v.Actions = commands{"erase": {"inspect.sh"}} }},
		{"empty action", "脚本名", func(v *service, _ *placement, _ *environment) { v.Actions = commands{"probe": {}} }},
		{"options", "脚本名", func(v *service, _ *placement, _ *environment) { v.Actions = commands{"probe": {"-h"}} }},
		{"traversal", "路径", func(v *service, _ *placement, _ *environment) { v.Actions = commands{"probe": {"../x"}} }},
		{"embedded secret", "敏感文件", func(v *service, _ *placement, _ *environment) { v.Actions = commands{"probe": {"unsafe.ps1"}} }},
		{"missing script", "missing", func(v *service, _ *placement, _ *environment) { v.Actions = commands{"probe": {"missing"}} }},
		{"invalid lease", "脚本名", func(_ *service, _ *placement, h *environment) { h.Lease = commands{"unknown": {"inspect.sh"}} }},
		{"missing probe", "健康检查", func(v *service, _ *placement, _ *environment) { v.Actions = nil }},
		{"incomplete lease", "更新锁", func(_ *service, _ *placement, h *environment) {
			h.Shared = true
			h.Lease = commands{"acquire": {"inspect.sh"}}
		}},
		{"outside inputs", "路径应对应", func(v *service, _ *placement, _ *environment) { v.Paths = map[string][]string{"api": {"src"}} }},
		{"unknown dependency", "未登记服务", func(v *service, _ *placement, _ *environment) { v.Deps = []string{"cache"} }},
		{"cycle", "依赖存在环", func(v *service, _ *placement, _ *environment) { v.BuildDeps = []string{"web"} }},
		{"unsafe argument", "秘密", func(v *service, _ *placement, _ *environment) {
			v.Actions = commands{"probe": {"inspect.sh", sampleAssignment + "unsafe-argument"}}
		}},
		{"valid", "", func(*service, *placement, *environment) {}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := service{Build: []string{"web"}, Paths: map[string][]string{"web": {"src"}}, Update: "restart", Actions: check, Deps: []string{"db"}}
			b := placement{Host: "server", Source: "preview"}
			h := environment{Kind: "local"}
			tt.alter(&svc, &b, &h)
			x := opsSpec{Services: map[string]service{"web": svc, "db": db}, Placements: map[string]placement{"web": b, "db": {Host: "server", Source: "existing"}}, Hosts: map[string]environment{"server": h}}
			writeOpsConfig(t, w, x)
			got, e := w.spec("")
			if tt.reason != "" {
				wantError(t, e, tt.reason)
				return
			}
			must(t, e)
			if !slices.Equal(got.Order, []string{"db", "web"}) || got.Services["db"].Update != "reuse" || got.Scripts["inspect.sh"] == "" {
				t.Fatal("incorrect dependency order or script hash")
			}
		})
	}
	x, e := w.spec("")
	must(t, e)
	_, e = trustOps(w, opsArgs{Confirm: true, Hash: x.Hash})
	must(t, e)
	write(t, script, "exit 1\n")
	_, _, e = w.trusted("")
	wantError(t, e, "NEEDS_REVIEW")
	_, e = trustOps(w, opsArgs{Confirm: true, Hash: x.Hash})
	wantError(t, e, "已变更")
	delete(x.Placements, "db")
	writeOpsConfig(t, w, x)
	_, e = w.spec("local")
	wantError(t, e, "遗漏服务")
	for _, file := range []string{"services.yaml", "environments.yaml", "operations/profiles/local.yaml"} {
		brokenRecord(t, w, file, func() error { _, e := w.spec(""); return e })
	}
	_, e = w.spec("../outside")
	wantError(t, e, "无效 ID")
	_, e = inspectOps(s.workspace("stranger"), opsArgs{})
	wantError(t, e, "")
	_, e = inspectOps(w, opsArgs{Profile: "missing"})
	wantError(t, e, "missing")
	_, e = trustOps(s.workspace("stranger"), opsArgs{Confirm: true})
	wantError(t, e, "")
	_, e = trustOps(w, opsArgs{})
	wantError(t, e, "")
	_, e = trustOps(w, opsArgs{Profile: "missing", Confirm: true})
	wantError(t, e, "missing")
	_, _, e = w.trusted("missing")
	wantError(t, e, "missing")
	conn := s.file(meta + "/local/connections.yaml")
	must(t, os.Rename(conn, s.file("saved.yaml")))
	_, e = w.spec("")
	wantError(t, e, "connections.yaml")
	linkDir(t, t.TempDir(), conn)
	_, e = w.spec("")
	wantError(t, e, "链接")
}
