package dm

import (
	"strings"
	"testing"
)

func TestContextChanges(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	q := Object{"id": "1"}
	ctx := s.ok("lead", "task context", q)
	q["since"] = ctx["cursor"]
	again := s.ok("lead", "task context", q)
	if again["unchanged"] != true || again["task"] != nil {
		t.Fatal(again)
	}
	in := Object{"id": "1", "summary": "样式已更新", "tests": "组件测试", "revision": ctx["task"].(Object)["revision"]}
	first := s.ok("dev-1", "task progress", in)
	in["revision"] = first["revision"]
	assertField(t, s.ok("dev-1", "task progress", in), "revision", in["revision"])
	changed := s.ok("lead", "task context", q)
	if changed["task"] == nil || changed["handovers"] != nil || changed["progress"].(Object)["tests"] != "组件测试" {
		t.Fatal(changed)
	}
	s.fail("unknown", "task context", q)
	data := s.ok("lead", "status brief", nil)
	assertField(t, data["guidance"].(Object), "preset", "flexible")
	assertField(t, s.ok("lead", "status brief", Object{"since": data["cursor"].(Object)}), "unchanged", true)
	p := s.file(meta + "/workspace.yaml")
	old := strings.Replace(content(t, p), "guidance:\n  preset: flexible\n", "", 1)
	write(t, p, old)
	assertField(t, s.ok("lead", "status brief", nil)["guidance"].(Object), "preset", "standard")
	write(t, p, old+"\nguidance:\n  preset: flexible\n  scenarios: {production: strict}\n  repositories:\n    web:\n      preset: standard\n      scenarios: {rewrite: strict}\n")
	for _, a := range [][]string{{"web", "rewrite", "strict"}, {"web", "check", "standard"}, {"api", "production", "strict"}, {"api", "check", "flexible"}} {
		g := s.ok("lead", "status brief", Object{"repo": a[0], "scenario": a[1]})["guidance"].(Object)
		assertField(t, g, "preset", a[2])
	}
}
func TestContextReceipts(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	v := Object{"id": "req", "target": "ops", "summary": "启动", "status": "started", "receipt": "真实回执"}
	prior := s.ok("lead", "session record", v)
	assertField(t, s.ok("lead", "session record", v), "updated", prior["updated"])
	assertField(t, s.ok("ops", "session receipt", Object{"id": "req"}), "status", "started")
	for _, actor := range []string{"dev-1", "other"} {
		s.fail(actor, "session receipt", Object{"id": "req"})
		s.fail(actor, "session record", mapsWith(v, "status", "done"))
	}
	s.fail("lead", "session receipt", Object{"id": "x"})
	s.fail("lead", "session receipt", Object{"id": ".."})
	fact := Object{"id": "topic", "topic": "工具版本", "kind": "technical", "text": "Go 1", "source": "测试", "evidence": "版本输出", "scope": "project"}
	request := Object{"fact": fact, "state": "active"}
	item := s.ok("lead", "memory put", request)
	request["revision"] = item["revision"]
	assertField(t, s.ok("lead", "memory put", request), "version", item["version"])
	fact["evidence"] = "工具链更新"
	assertField(t, s.ok("lead", "memory put", request), "revision", float64(2))
	cursor := s.ok("lead", "memory read", nil)["cursor"].(Object)
	s.ok("lead", "memory ack", cursor)
	s.ok("lead", "memory ack", cursor)
}
func TestHandoverRetainsSafePendingImage(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	m := mapsWith(supplement("old", flowBlock), "session", "ops")
	c := s.ok("ops", "figure collect", m)["added"].([]any)[0].(Object)
	v := Object{"id": "inflight", "target": "ops", "status": "pending", "summary": "只核对已有入口"}
	s.ok("lead", "session record", v)
	r := s.prepareAssigned("ops", "new-ops", true)
	r = s.ok("new-ops", "rotation accept", acceptInput(r))
	r = s.ok("new-ops", "rotation archive", archiveInput(r, "plan"))
	s.ok("new-ops", "rotation archive", archiveInput(r, "record"))
	assertField(t, s.ok("new-ops", "figure inbox", nil), "count", float64(1))
	assertField(t, s.ok("new-ops", "session receipt", Object{"id": "inflight"}), "status", "pending")
	v["status"] = "done"
	v["receipt"] = "已核对入口"
	assertField(t, s.ok("new-ops", "session record", v), "source", "lead")
	assertField(t, s.ok("lead", "session receipt", Object{"id": "inflight"}), "status", "done")
	s.ok("new-ops", "figure save", captureArgs(c))
	assertField(t, s.ok("new-ops", "figure inbox", nil), "count", float64(0))
}
