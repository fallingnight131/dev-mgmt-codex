package dm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (s sandbox) researchTask(id, topic string) {
	s.t.Helper()
	s.ok("lead", "task create", Object{"id": id, "non_code": true, "title": "选型提速可行性", "research_topic": topic, "requirements": "调研任务。验证分批查询。", "confirm": true})
}

func (s sandbox) finishResearch(id string, refs ...string) Object {
	s.t.Helper()
	in := s.finishInput(id, "single", false)
	n := in["notes"].(Object)[id].(Object)
	n["references"] = refs
	n["applicability"] = "仅适用于离线候选池"
	return in
}

func (s sandbox) researchHit(actor, id string) Object {
	s.t.Helper()
	r := s.ok(actor, "research find", Object{"id": id})
	items := r["items"].([]any)
	if len(items) != 1 {
		s.t.Fatal(r)
	}
	return items[0].(Object)
}

func TestResearchFinishAndReuse(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.researchTask("2", "候选池")
	for _, u := range []Object{{"id": "private", "role": "research", "task": "2"}, {"id": "shared", "role": "research"}, {"id": "peer", "role": "research", "task": "3"}} {
		s.ok("lead", "session bind", Object{"session": u, "confirm": true})
	}
	original := s.ok("private", "research write", Object{"topic": "候选池", "content": "按批次预加载，第一轮对照基准"})
	verify := s.ok("private", "research write", Object{"topic": "候选池", "type": "verification", "content": "验证环境 A"})
	const trial = "artifacts/experiments/选型/runs/002/results/input.csv"
	const extra = "docs/research/候选池/assets/说明.txt"
	write(t, s.file(trial), "elapsed,33")
	write(t, s.file(extra), "原附件")
	in := s.finishResearch("2", trial, trial, extra, original["path"].(string), "artifacts/experiments/选型/runs/002/", "工单 81")
	if turns := in["turns"].(Object); len(turns) != 1 || turns["private"] == nil {
		t.Fatal(turns)
	}
	receipt := s.archiveInput(in)
	status := s.ok("lead", "task finish-status", Object{"id": "2"})
	if status["stage"] != "prepared" || status["members"].(Object)["2"].(Object)["research"] == nil {
		t.Fatal(status)
	}
	if h := s.researchHit("shared", "2"); h["source"] != "active" || h["files"] != nil {
		t.Fatal("published too early", h)
	}
	receipt["receipts"] = Object{}
	s.refused("lead", "task archived", receipt, "归档回执")
	receipt["receipts"] = Object{"private": "archived-fixture"}
	s.ok("lead", "task archived", receipt)
	s.ok("lead", "task archived", receipt)
	var roles sessions
	must(t, s.workspace("lead").read(sessionsFile, &roles))
	if roles.find("private").ID != "" || roles.find("peer").ID == "" || roles.find("shared").ID == "" || roles.Primary.ID != "lead" || roles.Operations.ID != "ops" {
		t.Fatal(roles)
	}
	s.fail("private", "research find", Object{"id": "2"})
	h := s.researchHit("dev-1", "2")
	if h["state"] != "closed" || h["source"] != "edition" || h["integrity"] != "verified" || h["current"] != "same" || h["topic"] != "候选池" || len(h["files"].([]any)) != 4 {
		t.Fatal(h)
	}
	body := content(t, s.file(h["path"].(string)))
	for _, value := range []string{"仅适用于离线候选池", "需复验缓存", "保留排序约定", "private @ last-private", trial, original["sha256"].(string)} {
		if !strings.Contains(body, value) {
			t.Fatal("incomplete handover", value, body)
		}
	}
	s.ok("shared", "research write", Object{"topic": "候选池", "content": "第二版改为按需加载", "expected_sha256": original["sha256"]})
	must(t, os.Remove(s.file(verify["path"].(string))))
	write(t, s.file(trial), "elapsed,40")
	h = s.researchHit("dev-1", "2")
	if h["integrity"] != "verified" || h["current"] != "changed_or_missing" {
		t.Fatal(h)
	}
	for _, item := range h["files"].([]any) {
		e := item.(Object)
		got := content(t, s.file(e["snapshot"].(string)))
		if digest([]byte(got)) != e["sha256"] || e["path"] == trial && got != "elapsed,33" {
			t.Fatal(e)
		}
	}
	for _, term := range []string{"2", "选型提速", "候选池", "预加载", "可行性，基准", "候选池 离线", "runs/002"} {
		result := s.ok("shared", "research find", Object{"query": term})
		if result["total"] == float64(0) || result["items"].([]any)[0].(Object)["id"] != "2" {
			t.Fatal(term, result)
		}
	}
	ctx := s.ok("dev-1", "task context", Object{"id": "2"})
	if ctx["handovers"].(Object)["2"].(Object)["research"] == nil {
		t.Fatal(ctx)
	}
	before := s.task("1")
	s.ok("dev-1", "task progress", Object{"id": "1", "revision": before.Rev, "summary": "吸收调研 2 的设计。见 " + h["path"].(string)})
	if after := s.task("1"); after.Parent != "" || after.Repos["web"].Start != before.Repos["web"].Start || !strings.Contains(after.Summary, "调研 2") {
		t.Fatal(after)
	}
}

func TestResearchSameNameAndTampering(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	var files []string
	for _, id := range []string{"11", "12", "13"} {
		s.researchTask(id, "相同主题")
		write(t, s.file("docs/research/相同主题/调研.md"), map[string]string{"11": "旧方案", "12": "新方案", "13": "新方案"}[id])
		s.ok("lead", "task archived", s.archiveInput(s.finishResearch(id)))
		item := s.researchHit("ops", id)
		files = append(files, item["files"].([]any)[0].(Object)["snapshot"].(string))
	}
	if files[0] == files[1] || files[1] != files[2] {
		t.Fatal(files)
	}
	rows := s.ok("ops", "research find", Object{"query": "相同主题", "limit": 2})
	if len(rows["items"].([]any)) != 2 || rows["total"] != float64(4) {
		t.Fatal(rows)
	}
	write(t, s.file(files[0]), "已修改")
	bad := s.researchHit("ops", "11")
	if bad["integrity"] != "changed_or_missing" || bad["current"] != nil {
		t.Fatal(bad)
	}
	s.refused("ops", "task context", Object{"id": "11"}, "快照")
	s.researchTask("14", "相同主题")
	write(t, s.file("docs/research/相同主题/调研.md"), "旧方案")
	s.refused("lead", "task close", s.finishResearch("14"), "已保存的调研版本")
	if content(t, s.file(files[0])) != "已修改" || s.task("14").State == "closed" {
		t.Fatal("overwrote evidence")
	}
}

func TestResearchReceiptChecks(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.researchTask("1", "计时")
	path := s.file("docs/research/计时/调研.md")
	write(t, path, "原始")
	input := s.finishResearch("1")
	archive := s.archiveInput(input)
	write(t, path, "后续内容")
	s.refused("lead", "task archived", archive, "原件已变化")
	write(t, path, "原始")
	write(t, s.file("docs/research/计时/技术验证.md"), "新增")
	s.refused("lead", "task archived", archive, "文件范围已变化")
	revised := s.archiveInput(s.finishResearch("1"))
	s.refused("lead", "task archived", archive, "结束计划不匹配")
	s.ok("lead", "task archived", revised)
	doc := s.researchHit("ops", "1")
	must(t, os.Remove(s.file(doc["path"].(string))))
	if bad := s.ok("ops", "research find", Object{"id": "1"}); bad["total"] != float64(0) || len(bad["warnings"].([]any)) == 0 {
		t.Fatal(bad)
	}
}

func TestResearchPreservationBoundaries(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.fail("lead", "task create", Object{"id": "1", "title": "测试", "non_code": true, "research_topic": "../untrusted", "confirm": true})
	s.researchTask("1", "测试")
	w := s.workspace("lead")
	for _, ref := range []string{"docs/research/../secrets", "docs/research/测试/.env", "docs/research/测试/missing.md", "artifacts/experiments/测试/.git/config"} {
		s.fail("lead", "task close", s.finishResearch("1", ref))
	}
	input := s.finishResearch("1")
	input["notes"].(Object)["1"].(Object)["research_topic"] = "另一主题"
	s.fail("lead", "task close", input)
	write(t, s.file("docs/research/测试/调研.md"), sampleAssignment+strings.Repeat("n", 20))
	s.fail("lead", "task close", s.finishResearch("1"))
	s.fail("lead", "research find", Object{"id": "../not-a-task"})
	s.fail("lead", "research find", Object{"limit": -1})
	s.fail("lead", "research find", Object{"id": "missing"})
	items := s.ok("ops", "research find", Object{"query": "nnnnnn"})
	if items["total"] != float64(0) || len(items["warnings"].([]any)) == 0 {
		t.Fatal(items)
	}
	for _, p := range []string{"../x", ".dev-mgmt/creds"} {
		if _, e := w.pinResearch(p); e == nil {
			t.Fatal("unsafe file", p)
		}
	}
	if exists(s.file(meta + "/history/research")) {
		t.Fatal("published invalid snapshot")
	}
}

func TestResearchLegacyRelease(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.ok("lead", "task create", Object{"id": "2", "title": "原调研", "non_code": true, "confirm": true})
	a := Object{"session": "legacy", "original_path": "previous", "state": "verified", "revision": 0, "tasks": []string{"2"}, "last_turn": "turn6", "evidence": "已回读并保全旧调研原件", "safe_to_archive": true, "release_closed_research": true}
	bind := Object{"session": Object{"id": "legacy", "role": "research", "task": "2"}, "confirm": true}
	s.ok("lead", "session bind", bind)
	s.refused("lead", "session history", a, "尚未完结")
	// Reproduce an upgraded v0.14 workspace with a closed task and a
	// research binding still present, without fabricating a release receipt.
	w := s.workspace("lead")
	task := s.task("2")
	task.State = "closed"
	must(t, task.save(w))
	before := fingerprint(s.task("2"))
	status := func() Object {
		return s.ok("lead", "task finish-status", Object{"id": "2"})["members"].(Object)["2"].(Object)
	}
	if status()["archive"] != "research_pending" {
		t.Fatal(status())
	}
	a["session"] = "lead"
	s.refused("lead", "session history", a, "独占")
	a["session"] = "legacy"
	a["state"] = "blocked"
	s.fail("lead", "session history", a)
	a["state"] = "already_archived"
	a["receipt"] = "receipt-fixture"
	s.fail("lead", "session history", a)
	a["state"] = "verified"
	delete(a, "receipt")
	s.ok("lead", "session history", a)
	a["state"], a["revision"] = "already_archived", 1
	s.refused("lead", "session history", a, "平台已归档")
	a["receipt"] = "receipt-fixture"
	a["last_turn"] = "turn7"
	s.refused("lead", "session history", a, "复核")
	a["last_turn"] = "turn6"
	s.interrupt("lead", "session history", a, sessionsFile, 1)
	if status()["archive"] != "research_pending" {
		t.Fatal("partial unlink")
	}
	a["receipt"] = "other"
	s.fail("lead", "session history", a)
	a["receipt"] = "receipt-fixture"
	s.ok("lead", "session history", a)
	s.ok("lead", "session history", a)
	if status()["pending_research_sessions"] != nil || fingerprint(s.task("2")) != before {
		t.Fatal(status())
	}
	s.fail("legacy", "research find", Object{})
}

func TestResearchInterruptedFinish(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.ok("lead", "task create", Object{"id": "1", "title": "旧任务", "non_code": true, "confirm": true})
	s.ok("lead", "session bind", Object{"session": Object{"id": "old", "role": "research", "task": "1"}, "confirm": true})
	s.ok("old", "research write", Object{"topic": "实际主题", "content": "保留的调研原文"})
	in := s.finishResearch("1")
	in["notes"].(Object)["1"].(Object)["research_topic"] = "实际主题"
	s.interrupt("lead", "task close", in, finishFile("1"), 1)
	if s.task("1").State == "closed" {
		t.Fatal("closed before confirmation")
	}
	a := s.archiveInput(in)
	s.interrupt("lead", "task archived", a, sessionsFile, 1)
	s.ok("lead", "task archived", a)
	h := s.researchHit("ops", "1")
	if h["integrity"] != "verified" || h["topic"] != "实际主题" || len(h["files"].([]any)) != 1 {
		t.Fatal(h)
	}
	s.fail("old", "research find", Object{})
}

func TestResearchGuardsAndPermissions(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.researchTask("1", "文档")
	s.ok("lead", "session bind", Object{"session": Object{"id": "one", "role": "research", "task": "1"}, "confirm": true})
	w := s.workspace("lead")
	ex := experiment{ID: "ex", Repo: "web", Owner: "one", State: "active", Worktree: "worktrees/experiments/ex/web"}
	must(t, w.save("local/experiments/ex/web.yaml", ex))
	if p := s.ok("lead", "task close", Object{"id": "1"}); len(p["blocked"].([]any)) == 0 {
		t.Fatal(p)
	}
	ex.State = "closed"
	must(t, w.save("local/experiments/ex/web.yaml", ex))
	in := s.finishResearch("1")
	in["turns"] = Object{}
	s.refused("lead", "task close", in, "最后轮次")
	s.ok("lead", "task archived", s.archiveInput(s.finishResearch("1")))
	h := s.researchHit("ops", "1")
	if h["integrity"] != "verified" || h["source"] != "edition" || h["current"] != "handover_only" {
		t.Fatal(h)
	}
	var doc finishDocument
	must(t, w.read(finishNote("1"), &doc))
	doc.Research.Topic = "错误关联"
	must(t, w.save(finishNote("1"), doc))
	s.refused("ops", "task context", Object{"id": "1"}, "清单不符")
	if hits := s.ok("ops", "research find", Object{"id": "1"}); len(hits["warnings"].([]any)) == 0 || hits["total"] != float64(0) {
		t.Fatal(hits)
	}
	if hint := taskPrompt("结束选型调研任务"); !strings.Contains(hint, "task archived") {
		t.Fatal(hint)
	}
}

func TestResearchUnboundLegacyTopic(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	const src = "docs/research/同题/调研.md"
	write(t, s.file(src), "实验检索原文")
	s.ok("lead", "task create", Object{"id": "1", "title": "历史验证", "non_code": true, "confirm": true})
	s.ok("lead", "task archived", s.archiveInput(s.finishResearch("1", src)))
	h := s.researchHit("ops", "1")
	if h["topic"] != "同题" || h["integrity"] != "verified" {
		t.Fatal(h)
	}
	must(t, os.Remove(s.file(h["files"].([]any)[0].(Object)["snapshot"].(string))))
	if broken := s.researchHit("ops", "1"); broken["integrity"] != "changed_or_missing" {
		t.Fatal(broken)
	}
	w := s.workspace("lead")
	var doc finishDocument
	must(t, w.read(finishNote("1"), &doc))
	doc.Research.Files[0].Snapshot = meta + "/local/sessions.yaml"
	if doc.Research.valid() {
		t.Fatal("accepted unrelated work file")
	}
	doc.Research.Topic = "../tmp"
	if doc.Research.valid() {
		t.Fatal("accepted invalid topic")
	}
	doc.Path = "tasks/1/requirements.md"
	must(t, w.save(finishNote("1"), doc))
	if hits := s.ok("lead", "research find", Object{"id": "1"}); len(hits["warnings"].([]any)) != 1 || hits["total"] != float64(0) {
		t.Fatal(hits)
	}
	write(t, s.file(meta+"/"+finishNote("1")), "[")
	write(t, s.file(meta+"/tasks/2/task.yaml"), "[")
	write(t, s.file("docs/research/其他/旧.md"), "另一结果")
	if hits := s.ok("ops", "research find", Object{"query": "另一结果"}); len(hits["warnings"].([]any)) < 2 || hits["total"] != float64(1) {
		t.Fatal(hits)
	}
}

func TestResearchNoExternalCapture(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	if _, e := w.freezeResearch(task{Repos: map[string]*taskRepo{"web": {}}}, "../主题", &handoverNote{}); e == nil {
		t.Fatal("invalid topic on a task with code")
	}
	if _, e := w.researchPaths("../tmp", nil); e == nil {
		t.Fatal("escaped workspace")
	}
	write(t, s.file("docs/research"), "occupied")
	if hits := s.ok("lead", "research find", Object{}); len(hits["warnings"].([]any)) != 1 {
		t.Fatal(hits)
	}
	if _, e := w.pinResearch("artifacts/experiments/ex/missing"); e == nil {
		t.Fatal("missing evidence")
	}
	write(t, s.file("调研.md"), "保留")
	write(t, s.file(meta+"/history/research"), "existing")
	if _, e := w.pinResearch("调研.md"); e == nil {
		t.Fatal("clobbered storage")
	}
	if content(t, s.file(meta+"/history/research")) != "existing" {
		t.Fatal("overwrote blocked history")
	}
}

func TestResearchLegacyFind(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	write(t, s.file("调研.md"), "原项目历史调研")
	write(t, s.file("docs/research/旧材料.md"), "外部提供的人工记录")
	write(t, s.file("docs/research/索引/方案.md"), "手工补充的实验判断")
	write(t, s.file("docs/research/索引/原件.jpg"), "非文档")
	s.ok("lead", "task create", Object{"id": "2", "title": "专题调研", "non_code": true, "confirm": true})
	s.ok("lead", "task archived", s.archiveInput(s.finishResearch("2", "docs/research/旧材料.md")))
	s.ok("lead", "task create", Object{"id": "3", "title": "日常整理", "non_code": true, "confirm": true})
	s.ok("lead", "task archived", s.archiveInput(s.finishResearch("3")))
	h := s.researchHit("ops", "2")
	if h["source"] != "legacy" || h["files"] != nil {
		t.Fatal(h)
	}
	paths := []string{}
	result := s.ok("lead", "research find", Object{})
	for _, row := range result["items"].([]any) {
		x := row.(Object)
		if x["source"] == "current" {
			paths = append(paths, filepath.Base(x["path"].(string)))
		}
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"方案.md", "旧材料.md", "调研.md"}) {
		t.Fatal(paths)
	}
	if exists(s.file(meta+"/history/research")) || result["total"] != float64(4) {
		t.Fatal("unexpected migration", result)
	}
}
