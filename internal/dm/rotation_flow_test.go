package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func handoverInput(from string, archive bool) Object {
	return Object{"from": from, "mode": "normal", "last_turn": "turn-10", "title": "项目负责人", "stopped": true, "evidence": "已核实当前项目与原写入者退出", "archive": archive, "confirm": true,
		"note": Object{"progress": "完成第一阶段", "decisions": "保留原工作树", "open": "核对复验结果", "next": "继续开发", "memory_review": "已核对依据和修订，重复项已合并", "references": []string{"docs/README.md"}}}
}
func refInput(r Object) Object {
	return Object{"id": r["id"], "revision": r["revision"], "confirm": true}
}
func assignInput(r Object, next string) Object {
	a := refInput(r)
	a["next"], a["receipt"] = next, "空白会话已回读"
	return a
}
func acceptInput(r Object, trees ...string) Object {
	a := refInput(r)
	a["title"], a["note_hash"], a["last_turn"] = r["title"], r["note_hash"], r["last_turn"]
	a["evidence"], a["stopped"] = "已核实本机角色、标题和实际状态", true
	var receipts []Object
	for _, p := range trees {
		receipts = append(receipts, Object{"path": p, "managed": false})
	}
	a["trees"] = receipts
	return a
}
func archiveInput(r Object, action string) Object {
	a := refInput(r)
	a["session"], a["last_turn"], a["action"] = r["source"].(Object)["id"], r["last_turn"], action
	a["safe_to_archive"], a["evidence"] = true, "已核对任务、子会话和资源"
	if action == "record" {
		a["receipt"], a["archived"] = "已读取归档列表", true
	}
	return a
}
func (s sandbox) rotation(actor string, r Object) Object {
	s.t.Helper()
	return s.ok(actor, "rotation show", Object{"id": r["id"]})["rotation"].(Object)
}
func (s sandbox) prepareAssigned(from, next string, archive bool) Object {
	s.t.Helper()
	r := s.ok(from, "rotation prepare", handoverInput(from, archive))
	return s.ok(from, "rotation assign", assignInput(r, next))
}
func TestRotationPrimaryFlow(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	s.ok("lead", "init sessions", Object{"primary": "lead", "desktop": Object{"title": "keep", "operations": "bind", "history": "archive_verified", "inventory": []string{}}, "observed_title": "原项目", "receipt": "标题已回读", "confirm": true})
	a := handoverInput("lead", true)
	a["title"] = primaryTitle
	r := s.ok("lead", "rotation prepare", a)
	assertField(t, r, "stage", "prepared")
	assertField(t, r, "note", "handovers/primary/0001.md")
	doc := content(t, s.file(meta+"/"+r["note"].(string)))
	if !strings.Contains(doc, "继续开发") || strings.Contains(doc, "turn-10") {
		t.Fatal(doc)
	}
	s.refused("lead", "session bind", nil, "READ_ONLY")
	s.fail("lead", "rotation prepare", a)
	s.fail("lead", "rotation assign", assignInput(r, "ops"))
	s.fail("lead", "rotation assign", assignInput(r, "lead"))
	s.fail("lead", "rotation assign", mapsWith(assignInput(r, "new"), "receipt", " "))
	s.fail("outsider", "rotation show", Object{"id": r["id"]})
	s.fail("outsider", "rotation assign", assignInput(r, "new"))
	s.fail("lead", "rotation cancel", Object{"id": "missing", "confirm": true})
	s.fail("lead", "rotation cancel", nil)
	s.fail("lead", "rotation recover", refInput(r))
	r = s.ok("lead", "rotation assign", assignInput(r, "new"))
	s.fail("lead", "rotation assign", assignInput(r, "another"))
	s.fail("new", "rotation cancel", refInput(r))
	s.fail("new", "rotation accept", mapsWith(acceptInput(r), "revision", 1))
	s.fail("lead", "rotation accept", acceptInput(r))
	for k, v := range (Object{"title": "不一致", "stopped": false, "evidence": "", "note_hash": "wrong", "last_turn": "turn-11", "confirm": false}) {
		s.fail("new", "rotation accept", mapsWith(acceptInput(r), k, v))
	}
	s.fail("new", "rotation archive", archiveInput(r, "plan"))
	assertField(t, s.ok("new", "rotation show", Object{"id": r["id"]}), "read_only", true)
	r = s.ok("new", "rotation accept", acceptInput(r))
	assertField(t, r, "stage", "accepted")
	s.fail("lead", "session bind", Object{"session": session{ID: "stolen", Role: "primary"}, "confirm": true})
	s.fail("new", "rotation cancel", refInput(r))
	state := s.ok("new", "status", nil)
	assertField(t, state["desktop"].(Object), "primary", "new")
	assertField(t, state["desktop"].(Object), "title_verified", true)
	assertField(t, state["desktop"].(Object)["policy"].(Object), "history", "keep")
	s.fail("lead", "rotation archive", archiveInput(r, "plan"))
	s.fail("new", "rotation archive", archiveInput(r, "record"))
	s.fail("new", "rotation archive", archiveInput(r, "invalid"))
	s.fail("new", "rotation archive", archiveInput(r, "supplement"))
	for k, v := range (Object{"last_turn": "turn-11", "session": "ops", "evidence": " ", "safe_to_archive": false, "archived": true}) {
		s.fail("new", "rotation archive", mapsWith(archiveInput(r, "plan"), k, v))
	}
	r = s.ok("new", "rotation archive", archiveInput(r, "plan"))
	s.fail("new", "rotation archive", mapsWith(archiveInput(r, "record"), "receipt", ""))
	r = s.ok("new", "rotation archive", mapsWith(archiveInput(r, "supplement"), "last_turn", "turn-11"))
	assertField(t, r, "stage", "accepted")
	r = s.ok("new", "rotation archive", archiveInput(r, "plan"))
	assertField(t, r, "stage", "archive_ready")
	r = s.ok("new", "rotation archive", archiveInput(r, "record"))
	assertField(t, r, "stage", "archived")
	s.fail("new", "rotation archive", archiveInput(r, "record"))
	s.fail("new", "rotation archive", archiveInput(r, "keep"))
	if len(s.ok("lead", "rotation show", nil)["rotations"].([]any)) != 1 {
		t.Fatal("missing previous record")
	}
	if len(s.ok("ops", "rotation show", nil)["rotations"].([]any)) != 0 {
		t.Fatal("exposed rotation to unrelated operator")
	}
	r = s.prepareAssigned("new", "third", true)
	assertField(t, r, "note", "handovers/primary/0002.md")
	r = s.ok("third", "rotation accept", acceptInput(r))
	r = s.ok("third", "rotation archive", archiveInput(r, "keep"))
	assertField(t, r, "stage", "retained")
	if len(s.ok("third", "rotation show", nil)["rotations"].([]any)) != 2 {
		t.Fatal("history lost")
	}
}
func TestRotationEmergency(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	a := handoverInput("lead", false)
	s.fail("rescue", "rotation prepare", a)
	a["mode"] = "recovery"
	a["last_turn"] = ""
	s.fail("rescue", "rotation prepare", a)
	a["note"].(Object)["gaps"] = "历史不可读，已从工作区和实际分支恢复；排序需求待用户确认"
	s.fail("rescue", "rotation prepare", mapsWith(a, "archive", true))
	s.fail("rescue", "rotation prepare", mapsWith(a, "stopped", false))
	r := s.ok("rescue", "rotation prepare", a)
	assertField(t, r, "stage", "assigned")
	assertField(t, r, "next", "rescue")
	r = s.ok("rescue", "rotation accept", acceptInput(r))
	assertField(t, r, "stage", "retained")
	s.fail("rescue", "rotation archive", archiveInput(r, "plan"))
	assertField(t, s.ok("rescue", "status", nil)["sessions"].(Object)["primary_session"].(Object), "id", "rescue")
	a = handoverInput("ops", true)
	a["mode"] = "recovery"
	a["note"].(Object)["gaps"] = "原会话无响应，历史已分批核实"
	s.fail("outsider", "rotation prepare", a)
	r = s.ok("rescue", "rotation prepare", a)
	s.refused("rescue", "session bind", nil, "ROTATION_PENDING")
	assertField(t, s.ok("rescue", "ops route", Object{"request": "启动"}), "state", "handover")
	assertField(t, s.ok("rescue", "rotation check", Object{"session": "ops", "manual": true}), "blocked_by", "rotation")
	s.refused("ops", "preview watch", Object{"once": true}, "READ_ONLY")
	r = s.ok("rescue", "rotation assign", assignInput(r, "operator"))
	a["id"], a["revision"] = r["id"], r["revision"]
	r = s.ok("operator", "rotation prepare", a)
	r = s.ok("operator", "rotation accept", acceptInput(r))
	assertField(t, s.ok("rescue", "ops route", Object{"request": "启动"}), "target", "operator")
	s.refused("ops", "ops plan", nil, "OPERATIONS_REQUIRED")
	assertField(t, s.ok("operator", "ops route", Object{"request": "启动"}), "state", "execute")
	s.ok("rescue", "rotation archive", archiveInput(r, "keep"))
}
func TestRotationMemoryMaintenance(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	testSession(s, "study", "research")
	write(t, s.file("proof.txt"), "v1")
	fact := Object{"id": "proof", "topic": "构建方法", "kind": "technical", "text": "查阅配置", "source": "文档", "scope": "project", "files": []string{"proof.txt"}, "evidence": "已核实"}
	s.ok("study", "memory put", Object{"state": "active", "fact": fact})
	write(t, s.file("proof.txt"), "v2")
	r := s.prepareAssigned("study", "next", false)
	body := content(t, s.file(meta+"/"+r["note"].(string)))
	if !strings.Contains(body, "proof @2 (stale, project)") {
		t.Fatal(body)
	}
	s.refused("study", "memory put", nil, "READ_ONLY")
	s.ok("lead", "memory put", Object{"fact": Object{"id": "pending", "topic": "新发现", "kind": "experience", "text": "待核对", "source": "历史", "scope": "project"}})
	s.refused("next", "rotation accept", acceptInput(r), "STALE_HANDOVER")
	a := handoverInput("study", false)
	a["id"], a["revision"] = r["id"], r["revision"]
	s.fail("lead", "rotation prepare", mapsWith(a, "archive", true))
	r = s.ok("lead", "rotation prepare", a)
	assertField(t, r, "note", "handovers/research/0002.md")
	file := s.file(meta + "/" + r["note"].(string))
	original := content(t, file)
	write(t, file, "manual edits")
	s.fail("next", "rotation accept", acceptInput(r))
	if content(t, file) != "manual edits" {
		t.Fatal("clobbered user notes")
	}
	write(t, file, original)
	r = s.ok("next", "rotation accept", acceptInput(r))
	assertField(t, r, "stage", "retained")
	ctx := s.ok("next", "memory read", nil)
	if !ctx["full"].(bool) || len(ctx["items"].([]any)) != 0 {
		t.Fatal(ctx)
	}
	s.fail("study", "memory read", nil)
}
func TestRotationPrimaryUnavailableAfterPrepare(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	before := s.ok("lead", "rotation prepare", handoverInput("lead", true))
	info := s.ok("rescue", "status", nil)["rotation"].(Object)
	ref := info["recoverable_primary"].(Object)
	if len(info["pending"].([]any)) != 0 || len(ref) != 2 || ref["id"] != before["id"] || ref["revision"] != before["revision"] {
		t.Fatal(info)
	}
	s.fail("rescue", "rotation show", Object{"id": ref["id"]})
	a := handoverInput("lead", false)
	a["id"], a["revision"] = ref["id"], ref["revision"]
	s.fail("rescue", "rotation prepare", a)
	a["mode"], a["last_turn"] = "recovery", ""
	a["note"].(Object)["gaps"] = "原会话中断，无法读取最后一轮，按工作区恢复"
	s.fail("rescue", "rotation prepare", mapsWith(a, "revision", 0))
	r := s.ok("rescue", "rotation prepare", a)
	assertField(t, r, "stage", "assigned")
	assertField(t, r, "id", before["id"])
	assertField(t, r, "note", "handovers/primary/0002.md")
	a["revision"] = r["revision"]
	s.fail("other", "rotation prepare", a)
	s.fail("lead", "rotation assign", assignInput(r, "third"))
	r = s.ok("rescue", "rotation accept", acceptInput(r))
	assertField(t, r, "stage", "retained")
	if h := s.workspace("lead").lifecycle(lifecycleEvent{Event: "UserPromptSubmit", Prompt: "启动"}); !strings.Contains(h, "只读") {
		t.Fatal(h)
	}
	next := s.ok("rescue", "rotation prepare", handoverInput("rescue", true))
	s.fail("rescue", "rotation assign", assignInput(next, "lead"))
	s.ok("rescue", "rotation cancel", refInput(next))
}
func TestRotationSafety(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	a := handoverInput("ops", true)
	for k, v := range (Object{"mode": "other", "from": "fake", "title": "", "confirm": false, "evidence": sampleAssignment + "do-not-store", "stopped": false, "last_turn": "..", "note": Object{}}) {
		s.fail("lead", "rotation prepare", mapsWith(a, k, v))
	}
	file := s.file(meta + "/workspace.yaml")
	orig := content(t, file)
	write(t, file, strings.Replace(orig, "archive_after_handoff: true", "archive_after_handoff: false", 1))
	s.fail("lead", "rotation prepare", a)
	write(t, file, orig)
	write(t, s.file(meta+"/"+acceptanceFile), "active: {id: b}\n")
	s.refused("lead", "rotation prepare", a, "验收")
	write(t, s.file(meta+"/"+acceptanceFile), "{}\n")
	dep := s.file(meta + "/state/operations/deployments/b.yaml")
	write(t, dep, "state: switching\n")
	s.refused("lead", "rotation prepare", a, "部署")
	write(t, dep, "state: complete\n")
	c := s.file(meta + "/state/conflicts/case-b.yaml")
	write(t, c, "id: case-b\nstate: pending\nreport:\n  options:\n    - task: other\n")
	s.refused("lead", "rotation prepare", a, "冲突")
	write(t, c, "id: case-b\nstate: deferred\n")
	r := s.ok("lead", "rotation prepare", a)
	s.ok("lead", "rotation cancel", refInput(r))
	assertField(t, s.rotation("ops", r), "stage", "cancelled")
	s.ok("ops", "memory read", nil)
	if _, e := os.Stat(filepath.Join(s.dir, meta, r["note"].(string))); e != nil {
		t.Fatal(e)
	}
}
