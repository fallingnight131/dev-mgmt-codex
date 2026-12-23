package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcceptanceValidation(t *testing.T) {
	s, w, ver := acceptanceProject(t, false)
	outsider := s.workspace("unbound")
	wantError(t, safeObject(make(chan bool)), "")
	valid := request{Instance: "release", ID: "test", Task: "1", Criteria: "correct", Cases: []string{"export"}}
	_, e := requestAcceptance(outsider, valid)
	wantError(t, e, "会话")
	_, e = beginAcceptance(outsider, startBatch{Instance: "release"})
	wantError(t, e, "")
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	wantError(t, e, "没有待验收")
	_, e = finishAcceptance(outsider, finishArgs{})
	wantError(t, e, "")
	_, e = finishAcceptance(w, finishArgs{})
	wantError(t, e, "作业")
	_, e = resultAcceptance(w, resultArgs{})
	wantError(t, e, "不匹配")
	brokenRecord(t, w, acceptanceFile, func() error { _, e := requestAcceptance(w, valid); return e })
	brokenRecord(t, w, acceptanceFile, func() error { _, e := beginAcceptance(w, startBatch{Instance: "release"}); return e })
	brokenRecord(t, w, acceptanceFile, func() error { _, e := resultAcceptance(w, resultArgs{}); return e })
	brokenRecord(t, w, acceptanceFile, func() error { _, e := finishAcceptance(w, finishArgs{}); return e })
	must(t, w.save("state/previews/bad.yaml", version{ID: "bad"}))
	for _, edit := range []func(*request){
		func(q *request) { q.Task = "unknown" },
		func(q *request) { q.Cases = nil },
		func(q *request) { q.Profile = "../bad" },
		func(q *request) { q.Criteria = sampleAssignment + "dummy-text" },
		func(q *request) { q.Version = "../malicious" },
		func(q *request) { q.Version = "unregistered" },
		func(q *request) { q.Version = "bad" },
	} {
		q := valid
		edit(&q)
		_, e = requestAcceptance(w, q)
		wantError(t, e, "")
	}
	s.create("2", "web")
	another := valid
	another.Task = "2"
	another.Version = ver
	_, e = requestAcceptance(w, another)
	wantError(t, e, "未包含")
	_, e = requestAcceptance(w, valid)
	must(t, e)
	_, e = requestAcceptance(w, valid)
	wantError(t, e, "已排队")
	for _, bad := range []startBatch{{Instance: "release", Profile: "../bad"}, {Instance: "release", Setup: sampleAssignment + "sample-text"}, {Instance: "release", Profile: "no-such-profile"}} {
		_, e = beginAcceptance(w, bad)
		wantError(t, e, "")
	}
	brokenRecord(t, w, instancesFile, func() error { _, e := beginAcceptance(w, startBatch{Instance: "release"}); return e })
	brokenRecord(t, w, "tasks/1/task.yaml", func() error { _, e := beginAcceptance(w, startBatch{Instance: "release"}); return e })
	brokenRecord(t, w, "services.yaml", func() error { _, e := beginAcceptance(w, startBatch{Instance: "release"}); return e })
	path := s.preview("web", "main.txt")
	old := content(t, path)
	write(t, path, "manual")
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	wantError(t, e, "PREVIEW_MODIFIED")
	write(t, path, old)
	dir := s.file(meta + "/acceptance")
	renamed := s.file("saved-acceptance")
	must(t, os.Rename(dir, renamed))
	write(t, dir, "owned")
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	wantError(t, e, "")
	if content(t, dir) != "owned" {
		t.Fatal("overwrote occupied path")
	}
	must(t, os.Remove(dir))
	must(t, os.Rename(renamed, dir))
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	must(t, e)
	active := currentBatch(t, w, "")
	_, e = requestAcceptance(w, valid)
	wantError(t, e, "验收中")
	r := resultArgs{Batch: active.ID, Task: "1", Outcome: "passed", Evidence: "output matches"}
	_, e = resultAcceptance(outsider, r)
	wantError(t, e, "会话")
	brokenRecord(t, w, "tasks/1/task.yaml", func() error { _, e := resultAcceptance(w, r); return e })
	for _, invalid := range []resultArgs{
		{Batch: r.Batch, Task: "unknown"},
		{Batch: r.Batch, Task: "1", Outcome: "unknown"},
		{Batch: r.Batch, Task: "1", Outcome: "passed", Evidence: sampleAssignment + "sample-value"},
		{Batch: r.Batch, Task: "1", Outcome: "failed", Evidence: "failed", Artifacts: []string{"missing"}},
	} {
		_, e = resultAcceptance(w, invalid)
		wantError(t, e, "")
	}
	write(t, path, "manual")
	_, e = resultAcceptance(w, r)
	wantError(t, e, "PREVIEW_MODIFIED")
	write(t, path, old)
	_, e = resultAcceptance(rejectRecord(t, w, "/result.yaml", 1), r)
	wantError(t, e, errInterrupted.Error())
	finish := finishArgs{Batch: r.Batch, JobsStopped: true, Interrupt: true}
	_, e = finishAcceptance(w, finish)
	wantError(t, e, "")
	finish.Confirm = true
	_, e = finishAcceptance(w, finish)
	wantError(t, e, "中断原因")
	finish.Reason = "user stopped"
	for _, name := range []string{"/result.yaml", acceptanceFile} {
		_, e = finishAcceptance(rejectRecord(t, w, name, 1), finish)
		wantError(t, e, errInterrupted.Error())
		currentBatch(t, w, "")
	}
	// Releasing a batch must never refresh a checkout.
	write(t, path, "manual")
	res, e := finishAcceptance(w, finish)
	must(t, e)
	if res.(Object)["refresh_error"] != nil || content(t, path) != "manual" {
		t.Fatal("batch release tried to publish an update")
	}
}

func TestAcceptanceQueueReasons(t *testing.T) {
	s, w, ver := acceptanceProject(t, false)
	s.create("2", "web")
	old := request{Instance: "release", ID: "old", Task: "1", Criteria: "title", Cases: []string{"export"}, Version: ver}
	_, e := requestAcceptance(w, old)
	must(t, e)
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "updated")
	applyTargets(s, "update", runTarget{ID: "release"})
	for _, tc := range []struct{ id, task, profile, sample string }{
		{"other", "1", "remote", ""}, {"absent", "2", "", ""}, {"missing-sample", "1", "", "missing"}, {"one", "1", "", ""}, {"duplicate", "1", "", ""}, {"next", "2", "", ""},
	} {
		q := request{Instance: "release", ID: tc.id, Task: tc.task, Criteria: "review", Cases: []string{"one"}, Profile: tc.profile}
		if tc.sample != "" {
			q.Baselines = []string{tc.sample}
		}
		_, e = requestAcceptance(w, q)
		must(t, e)
	}
	_, e = beginAcceptance(w, startBatch{Instance: "release", Requests: []string{"old", "other", "absent", "missing-sample", "one", "duplicate"}})
	must(t, e)
	a, e := w.acceptance()
	must(t, e)
	if a.Active == nil || len(a.Active.Tasks) != 1 || a.Active.Tasks["1"].Request.ID != "one" || len(a.Queue) != 6 {
		t.Fatal(a)
	}
	for i, reason := range []string{"等待预览", "运行配置", "未包含", "基准缺失", "单独验收", "后续组批"} {
		if !strings.Contains(a.Queue[i].Reason, reason) {
			t.Fatalf("%d: %q", i, a.Queue[i].Reason)
		}
	}
}

func TestAcceptanceEvidenceRechecked(t *testing.T) {
	s, w, ver := acceptanceProject(t, false)
	save := func(id, batch string) string {
		write(t, s.file(id+".txt"), "original")
		r := s.ok("dev-1", "artifact save", Object{"id": id, "task": "1", "scene": "导出", "source": "verified", "batch": batch, "files": []string{id + ".txt"}, "reviewed": true})
		return s.file(r["files"].([]any)[0].(Object)["path"].(string))
	}
	sample := save("sample", "")
	_, e := setBaseline(w, baselineArgs{Sample: baseline{ID: "ref", Asset: "sample", Scope: "report", Conditions: "stable"}, Confirm: true})
	must(t, e)
	_, e = requestAcceptance(w, request{Instance: "release", Task: "1", Version: ver, Criteria: "unchanged", Cases: []string{"compare"}, Baselines: []string{"ref"}, Output: true})
	must(t, e)
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	must(t, e)
	b := currentBatch(t, w, "")
	asset := save("proof", b.ID)
	r := resultArgs{Batch: b.ID, Task: "1", Outcome: "passed", Evidence: "report", Artifacts: []string{"proof"}}
	_, e = resultAcceptance(w, r)
	wantError(t, e, "对比结论")
	r.Comparison = "no differences"
	write(t, sample, "tampered")
	_, e = resultAcceptance(w, r)
	wantError(t, e, "样本")
	write(t, sample, "original")
	var baselines map[string]confirmedSample
	must(t, w.read(baselineFile, &baselines))
	before := baselines["ref"]
	changed := before
	changed.Sample.Scope = "another report"
	baselines["ref"] = changed
	must(t, w.save(baselineFile, baselines))
	_, e = resultAcceptance(w, r)
	wantError(t, e, "基准已变化")
	baselines["ref"] = before
	must(t, w.save(baselineFile, baselines))
	_, e = resultAcceptance(w, r)
	must(t, e)
	f := finishArgs{Batch: b.ID, JobsStopped: true}
	for _, p := range []string{sample, asset} {
		write(t, p, "modified")
		_, e = finishAcceptance(w, f)
		wantError(t, e, "")
		currentBatch(t, w, "")
		write(t, p, "original")
	}
	_, e = finishAcceptance(w, f)
	must(t, e)
}
