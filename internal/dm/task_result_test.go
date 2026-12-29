package dm

import (
	"maps"
	"os"
	"strings"
	"testing"
)

func (s sandbox) resultRequest(id string, files ...string) Object {
	return Object{"id": id, "revision": s.task(id).Rev, "title": "批量缓存方案", "summary": "减少往返次数", "applicability": "限离线模式", "references": []string{"工单 212"}, "files": files}
}

func (s sandbox) oneResult(actor string, q Object) Object {
	s.t.Helper()
	hits := s.ok(actor, "task results", q)
	if hits["total"] != float64(1) || len(hits["warnings"].([]any)) != 0 {
		s.t.Fatal(hits)
	}
	return hits["items"].([]any)[0].(Object)
}

func TestTaskResultsEndToEnd(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.emptyTask("1")
	s.create("2", "web")
	const design = "docs/design/cache.md"
	const run = "artifacts/experiments/cache/runs/002/time.csv"
	write(t, s.file(design), "预加载候选商品")
	write(t, s.file(run), "time,4")
	a := s.resultRequest("1", design, run, design)
	s.fail("dev-2", "task result", a)
	v1 := s.ok("dev-1", "task result", a)
	if v1["version"] != float64(1) {
		t.Fatal(v1)
	}
	s.fail("dev-1", "task result", a)
	h := s.oneResult("dev-2", Object{"query": "预加载，工单 212"})
	if h["source"] != "milestone" || h["integrity"] != "unchecked" || len(h["files"].([]any)) != 2 {
		t.Fatal(h)
	}
	first := s.oneResult("dev-2", Object{"id": "1", "version": 1})
	if first["current"] != "same" || first["integrity"] != "verified" || !strings.Contains(content(t, s.file(first["path"].(string))), "限离线模式") {
		t.Fatal(first)
	}
	write(t, s.file(design), "增量筛选候选商品")
	s.ok("dev-1", "task add", s.addRequest("1", "dev-1", "web"))
	head := gitTest(t, s.tree("1", "web"), "rev-parse", "HEAD")
	s.ok("dev-1", "task result", s.resultRequest("1", design, run))
	h = s.oneResult("dev-2", Object{"id": "1", "version": 2})
	if !strings.Contains(content(t, s.file(h["path"].(string))), head) {
		t.Fatal("missing code version")
	}
	if h["files"].([]any)[0].(Object)["snapshot"] != first["files"].([]any)[0].(Object)["snapshot"] {
		t.Fatal("duplicate copy of identical input")
	}
	if x := s.ok("lead", "task results", Object{"id": "1", "limit": 1}); x["total"] != float64(3) || len(x["items"].([]any)) != 1 || x["items"].([]any)[0].(Object)["version"] != float64(2) {
		t.Fatal(x)
	}
	q := s.finishResearch("1")
	note := q["notes"].(Object)["1"].(Object)
	note["files"] = []string{design}
	r := s.archiveInput(q)
	if s.ok("lead", "task finish-status", Object{"id": "1"})["members"].(Object)["1"].(Object)["result_versions"] != float64(2) {
		t.Fatal("results missing before archive")
	}
	s.ok("lead", "task archived", r)
	write(t, s.file(design), "全新草案")
	must(t, os.Rename(s.file(run), s.file("archived.csv")))
	first = s.oneResult("dev-2", Object{"id": "1", "version": 1})
	f := first["files"].([]any)[1].(Object)
	if first["state"] != "closed" || first["current"] != "changed_or_missing" || first["integrity"] != "verified" || content(t, s.file(f["snapshot"].(string))) != "预加载候选商品" {
		t.Fatal(first)
	}
	hits := s.ok("dev-2", "task results", Object{"id": "1"})
	last := hits["items"].([]any)[0].(Object)
	if last["source"] != "edition" || last["current"] != "changed_or_missing" || last["integrity"] != "verified" || !strings.Contains(content(t, s.file(last["path"].(string))), first["path"].(string)) {
		t.Fatal(last)
	}
	s.fail("lead", "task result", s.resultRequest("1", design))
	// The receiver chooses what to adopt. Nothing links its branch ancestry
	// to the referenced task, and no copy of the other checkout is needed.
	receiver := s.resultRequest("2")
	receiver["references"] = []string{"采用任务 1 v1 的查询策略", first["path"].(string)}
	s.ok("dev-2", "task result", receiver)
	if got := s.task("2"); got.Parent != "" || len(got.Depends) > 0 || got.Repos["web"].Origin != nil || gitTest(t, s.tree("2", "web"), "rev-parse", "HEAD") != got.Repos["web"].Start {
		t.Fatal(got)
	}
	if s.oneResult("ops", Object{"query": "采用任务 1 v1"})["id"] != "2" {
		t.Fatal("citation not found")
	}
}

func TestTaskResultEvidence(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.ok("dev-1", "research write", Object{"topic": "候选池", "content": "技术对照报告"})
	const doc = "docs/design/ReadMe.md"
	write(t, s.file(doc), "保留原件")
	q := s.finishResearch("1")
	n := q["notes"].(Object)["1"].(Object)
	n["research_topic"] = "候选池"
	n["files"] = []string{doc}
	in := s.archiveInput(q)
	write(t, s.file(doc), "unreviewed changes")
	s.fail("lead", "task archived", in)
	if !exists(s.tree("1", "web")) {
		t.Fatal("premature cleanup")
	}
	write(t, s.file(doc), "保留原件")
	s.ok("lead", "task archived", in)
	h := s.oneResult("lead", Object{"id": "1"})
	if h["topic"] != "候选池" || h["current"] != "same" || len(h["files"].([]any)) != 2 {
		t.Fatal(h)
	}
	if legacy := s.researchHit("lead", "1"); legacy["topic"] != "候选池" {
		t.Fatal(legacy)
	}
}

func TestTaskResultTamper(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	const path = "docs/cache.md"
	write(t, s.file(path), "evidence")
	s.ok("dev-1", "task result", s.resultRequest("1", path))
	a := s.archiveInput(s.finishResearch("1"))
	doc := s.task("1").Results[0].Document
	snapshot := s.file(doc.Research.Files[0].Snapshot)
	write(t, snapshot, "unexpected")
	s.refused("lead", "task archived", a, "阶段成果")
	query := Object{"id": "1", "version": 1}
	r := s.ok("lead", "task results", query)
	if len(r["warnings"].([]any)) == 0 || r["items"].([]any)[0].(Object)["integrity"] != "changed_or_missing" || !exists(s.tree("1", "web")) {
		t.Fatal(r)
	}
	write(t, snapshot, "evidence")
	write(t, s.file(meta+"/"+doc.Path), "changed")
	r = s.ok("lead", "task results", query)
	if len(r["warnings"].([]any)) == 0 || r["total"] != float64(0) {
		t.Fatal("accepted tampered note", r)
	}
	x := s.task("1")
	x.Results[0].Version = 4
	must(t, x.save(s.workspace("lead")))
	r = s.ok("lead", "task results", query)
	if len(r["warnings"].([]any)) == 0 || r["total"] != float64(0) {
		t.Fatal("accepted wrong version", r)
	}
}

func TestTaskResultRecovery(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.emptyTask("1")
	req := s.resultRequest("1")
	s.interrupt("dev-1", "task result", req, "tasks/1/task.yaml", 1)
	if got := s.ok("lead", "task results", Object{"id": "1", "version": 1}); got["total"] != float64(0) {
		t.Fatal("orphan exposed as saved", got)
	}
	s.ok("dev-1", "task result", req)
	h := s.oneResult("lead", Object{"id": "1", "version": 1})
	if h["current"] != "handover_only" || h["integrity"] != "verified" || h["version"] != float64(1) {
		t.Fatal(h)
	}
	s.ok("lead", "task archived", s.archiveInput(s.finishResearch("1")))
	got := s.ok("lead", "task results", Object{"id": "1"})
	edition := got["items"].([]any)[0].(Object)
	if edition["source"] != "edition" || edition["current"] != "handover_only" {
		t.Fatal(got)
	}
}

func TestTaskResultPrivateAndInvalid(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.emptyTask("1")
	write(t, s.file("docs/secret.txt"), sampleAssignment+"not-a-real-key")
	write(t, s.file("docs/.env"), "private")
	write(t, s.file("notes"), "unmanaged")
	linkDir(t, s.file("docs"), s.file("artifacts/escape"))
	for _, name := range []string{"docs/secret.txt", "docs/.env", "notes", "docs", "docs/../notes", "artifacts/escape/secret.txt", "docs/missing"} {
		s.fail("lead", "task result", s.resultRequest("1", name))
	}
	r := s.resultRequest("1")
	for _, x := range []Object{{"id": "9"}, {"title": " "}, {"summary": ""}, {"applicability": sampleAssignment + "private-value"}} {
		in := maps.Clone(r)
		maps.Copy(in, x)
		s.fail("lead", "task result", in)
	}
	if len(s.task("1").Results) != 0 {
		t.Fatal("registered invalid results")
	}
	for _, q := range []Object{{"limit": -1}, {"version": -1}, {"version": 1}, {"id": ".."}} {
		s.fail("lead", "task results", q)
	}
	s.fail("outside", "task results", nil)
	s.fail("lead", "research find", Object{"id": "1", "version": 1})
}

func TestTaskResultLegacyDiscovery(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.emptyTask("2")
	w := s.workspace("lead")
	s.ok("dev-2", "task checkpoint", Object{"id": "2", "revision": s.task("2").Rev, "note": Object{"progress": "仍在初步排查", "next": "继续", "decisions": "检查冷启动"}})
	if h := s.oneResult("dev-1", Object{"query": "冷启动"}); h["summary"] != "仍在初步排查" {
		t.Fatal(h)
	}
	catalog := assets{Items: []artifact{{ID: "out-1", Task: "1", Kind: "reports", Scene: "压测报表"}, {ID: "out-2", Task: "1", Removed: "retired"}}, Figures: map[string]*figure{"chart": {ID: "chart", Task: "1", Title: "链路图", Aliases: []string{"响应时间"}}}}
	must(t, w.save(artifactFile, catalog))
	h := s.oneResult("dev-2", Object{"query": "feat/1 压测报表 响应时间"})
	if h["source"] != "active" || len(h["artifacts"].([]any)) != 1 || h["figures"].([]any)[0] != "chart" {
		t.Fatal(h)
	}
	x := s.task("1")
	x.State = "closed"
	must(t, x.save(w))
	write(t, s.file(meta+"/tasks/1/result.md"), "早期交付说明")
	if h = s.oneResult("dev-2", Object{"query": "早期交付"}); h["source"] != "legacy" || h["files"] != nil {
		t.Fatal(h)
	}
	corruptRecord(t, w, artifactFile)
	corruptRecord(t, w, checkpointPath("2"))
	if partial := s.ok("dev-2", "task results", Object{"id": "2"}); len(partial["warnings"].([]any)) != 2 || partial["total"] != float64(1) {
		t.Fatal(partial)
	}
}

func TestTaskResultRepositoryGuards(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	tr := s.task("1")
	q := taskResultArgs{ID: "1", Revision: tr.Rev, Title: "交接", Summary: "验证"}
	brokenRecord(t, w, "repositories.yaml", func() error { _, e := publishResult(w, q); return e })
	_, e := publishResult(rejectGit(t, w, 1, "rev-parse", "--quiet"), q)
	wantError(t, e, "分支版本")
	q.Summary = strings.Repeat("x", 257<<10)
	_, e = publishResult(w, q)
	wantError(t, e, "精简")
	tr.Repos["web"].Retired = true
	must(t, tr.save(w))
	s.ok("lead", "task result", s.resultRequest("1"))
	if x := s.oneResult("lead", Object{"id": "1", "version": 1}); x["current"] != "handover_only" {
		t.Fatal(x)
	}
}
