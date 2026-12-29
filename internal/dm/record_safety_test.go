package dm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestResearchUpdates(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	req := researchArgs{Topic: "文档生成", Type: "verification", Content: "first\n"}
	_, e := research(s.workspace("ops"), req)
	wantError(t, e, "职责")
	for _, r := range []researchArgs{{Topic: "../etc"}, {Topic: "doc", Type: "other"}, {Topic: "doc", Content: "api_key=" + "badexample"}, {Topic: "absent", Expected: "old"}} {
		_, e := research(w, r)
		wantError(t, e, "")
	}
	r, e := research(w, req)
	must(t, e)
	file := s.file(r.(Object)["path"].(string))
	if filepath.Base(file) != "技术验证.md" || content(t, file) != req.Content {
		t.Fatal("wrong report")
	}
	req.Expected = r.(Object)["sha256"].(string)
	req.Content = ""
	_, e = research(w, req)
	wantError(t, e, "空")
	req.Content = "second\n"
	_, e = research(w, req)
	must(t, e)
	if content(t, s.file(meta+"/history/research/"+req.Expected+".md")) != "first\n" || content(t, file) != "second\n" {
		t.Fatal("lost version")
	}
	_, e = research(w, req)
	wantError(t, e, "DOC_CHANGED")
	write(t, file, sampleAssignment+"sample-secret")
	req.Expected = digest([]byte(content(t, file)))
	_, e = research(w, req)
	wantError(t, e, "敏感")
	if exists(s.file(meta + "/history/research/" + req.Expected + ".md")) {
		t.Fatal("sensitive history")
	}
	write(t, s.file("docs/research/collision/assets"), "manual")
	_, e = research(w, researchArgs{Topic: "collision"})
	wantError(t, e, "")
	if exists(s.file("docs/research/collision/调研.md")) {
		t.Fatal("wrote despite invalid assets directory")
	}
	must(t, os.MkdirAll(s.file("docs/research/folder/调研.md"), 0700))
	_, e = research(w, researchArgs{Topic: "folder"})
	wantError(t, e, "")
	target := t.TempDir()
	linkDir(t, target, s.file("docs/research/link"))
	_, e = research(w, researchArgs{Topic: "link"})
	wantError(t, e, "")
	if exists(filepath.Join(target, "调研.md")) {
		t.Fatal("rewrote through a symlink")
	}
}

func TestResearchHistoryProtection(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	doc := s.file("docs/research/test/调研.md")
	write(t, doc, "untouched")
	a := researchArgs{Topic: "test", Expected: digest([]byte("untouched")), Content: "update"}
	backup := s.file(meta + "/history/research/" + a.Expected + ".md")
	write(t, backup, "hand edited backup")
	_, e := research(w, a)
	wantError(t, e, "")
	if content(t, doc) != "untouched" || content(t, backup) != "hand edited backup" {
		t.Fatal("overwrote edited history or primary file")
	}
}

func TestProgressWriteProtection(t *testing.T) {
	s, w, _ := cleanupFixture(t)
	x := s.task("1")
	x.State = "developing"
	x.Repos = map[string]*taskRepo{"app": {Owner: "dev-1"}}
	must(t, x.save(w))
	a := progressArgs{ID: x.ID, Revision: x.Rev, Summary: "ready", State: "developing"}
	_, e := progress(s.workspace("ops"), a)
	wantError(t, e, "负责")
	for _, change := range []func(*progressArgs){
		func(p *progressArgs) { p.ID = "missing" },
		func(p *progressArgs) { p.Revision++ },
		func(p *progressArgs) { p.Summary = sampleAssignment + "sample-secret" },
		func(p *progressArgs) { p.Summary = "" },
		func(p *progressArgs) { p.State = "closed" },
	} {
		b := a
		change(&b)
		_, e := progress(w, b)
		wantError(t, e, "")
	}
	_, e = progress(rejectRecord(t, w, "/progress/", 1), a)
	wantError(t, e, errInterrupted.Error())
	if s.task(x.ID).Rev != x.Rev {
		t.Fatal("progress was acknowledged before storage")
	}
	x.Repos = map[string]*taskRepo{"app": {Parked: "receipt"}}
	must(t, x.save(w))
	a.Revision = x.Rev
	_, e = progress(w, a)
	must(t, e)
	x = s.task(x.ID)
	if x.Repos["app"].Parked != "receipt" {
		t.Fatal("progress restored a released checkout")
	}
	a.Revision = x.Rev
	a.State = "paused"
	_, e = progress(w, a)
	must(t, e)
	if got := s.task(x.ID); got.State != "paused" || got.Summary != a.Summary || got.Rev != x.Rev+1 {
		t.Fatal(got)
	}
}

func TestLocalIssueProtection(t *testing.T) {
	s, w, x := cleanupFixture(t)
	outsider := s.workspace("outsider")
	i := issue{ID: "bug", Title: "page", Actual: "blank", Artifacts: []string{x.ID}, Ticket: &ticket{Platform: "github", Project: "org/sample", Number: "3", URL: "https://example.invalid/issues/3"}}
	_, e := putIssue(outsider, i)
	wantError(t, e, "职责")
	for _, v := range []issue{
		{ID: "../bad"}, {ID: "bad"}, {ID: "b", Title: "x", Actual: "1", Ticket: &ticket{Platform: "github", Project: "p", Number: "1", URL: "https://example.invalid/?query"}},
		{ID: "b", Title: "x", Actual: "1", Artifacts: []string{"missing"}}, {ID: "b", Title: "x", Actual: "1", Tasks: []string{"missing"}},
	} {
		_, e := putIssue(w, v)
		wantError(t, e, "")
	}
	_, e = putIssue(rejectRecord(t, w, "issues/bug/history/", 1), i)
	wantError(t, e, errInterrupted.Error())
	_, e = w.issue(i.ID)
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	// Interrupt after saving the issue, before recording the reverse link.
	path := "tasks/1/task.yaml"
	registered := s.task("1")
	registered.Repos = map[string]*taskRepo{"web": {Branch: "fix/page"}}
	must(t, registered.save(w))
	_, e = putIssue(w, i)
	must(t, e)
	s.interrupt("lead", "issue link", Object{"id": i.ID, "revision": 1, "task": "1", "task_revision": registered.Rev, "confirm": true}, path, 1)
	if len(s.task("1").Issues) != 0 {
		t.Fatal("did not hit reciprocal-link checkpoint")
	}
	saved, e := w.issue(i.ID)
	must(t, e)
	if saved.Revision != 2 || saved.Ticket.Number != "3" {
		t.Fatal(saved)
	}
	_, e = putIssue(w, i)
	wantError(t, e, "STALE_REVISION")
	saved.Ticket = nil
	saved.Tasks = nil
	_, e = putIssue(rejectRecord(t, w, path, 1), saved)
	wantError(t, e, errInterrupted.Error())
	saved, e = w.issue(i.ID)
	must(t, e)
	if saved.Ticket == nil || !slices.Equal(saved.Tasks, []string{"1"}) {
		t.Fatal("lost ticket or task")
	}
	_, e = putIssue(w, saved)
	must(t, e)
	if !slices.Equal(s.task("1").Issues, []string{i.ID}) {
		t.Fatal("reverse link not repaired")
	}
	if len(s.ok("ops", "issue list", nil)["issues"].([]any)) != 1 || s.ok("lead", "issue show", Object{"id": i.ID})["revision"] != float64(4) {
		t.Fatal("duplicate or missing issue")
	}
	j := i
	j.ID = "duplicate"
	_, e = putIssue(w, j)
	wantError(t, e, "已关联")
	other := task{ID: "2", State: "developing", Issues: []string{i.ID}}
	must(t, other.save(w))
	wantError(t, rejectRecord(t, w, "issues/bug/history/", 1).linkIssues(other), errInterrupted.Error())
	must(t, w.linkIssues(other))
	must(t, w.linkIssues(other))
	linked, e := w.issue(i.ID)
	must(t, e)
	if !slices.Equal(linked.Tasks, []string{"1", "2"}) {
		t.Fatal(linked)
	}
	_, e = w.issue("../outside")
	wantError(t, e, "无效")
	must(t, w.save("issues/mismatch/issue.yaml", issue{ID: "wrong"}))
	_, e = putIssue(w, linked)
	wantError(t, e, "路径不符")
}

func TestLocalIssueDrafts(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	i := issue{ID: "test", Title: "missing", Actual: "empty"}
	_, e := putIssue(w, i)
	must(t, e)
	a := draftArgs{ID: i.ID, Type: "workitem"}
	_, e = issueDraft(s.workspace("outside"), a)
	wantError(t, e, "职责")
	for _, x := range []draftArgs{{ID: "absent"}, {ID: i.ID, Type: "publish"}, {ID: i.ID, Content: sampleAssignment + "sample-secret"}} {
		_, e := issueDraft(w, x)
		wantError(t, e, "")
	}
	v, e := issueDraft(w, a)
	must(t, e)
	path := s.file(v.(Object)["path"].(string))
	if v.(Object)["published"] != false || !strings.Contains(content(t, path), "empty") {
		t.Fatal(v)
	}
	must(t, os.Rename(path, path+".original"))
	must(t, os.Mkdir(path, 0700))
	_, e = issueDraft(w, a)
	wantError(t, e, "")
}

func TestDraftCollision(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	s.ok("lead", "issue put", Object{"id": "draft", "title": "T", "actual": "A"})
	a := Object{"id": "draft", "content": "first"}
	one := s.file(s.ok("lead", "issue draft", a)["path"].(string))
	a["content"] = "alternative"
	two := s.file(s.ok("lead", "issue draft", a)["path"].(string))
	write(t, two, "manually edited")
	s.fail("lead", "issue draft", a)
	if content(t, one) != "first" || content(t, two) != "manually edited" {
		t.Fatal("overwrote user's content")
	}
}

func TestRecordPathProtection(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	_, e := w.issues()
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	s.setup(nil)
	write(t, s.file(meta+"/issues/pending/draft.md"), "not an issue record")
	list, e := w.issues()
	must(t, e)
	if len(list) != 0 {
		t.Fatal("draft mistaken for a registered issue")
	}
	wantError(t, w.linkIssues(task{ID: "1", Issues: []string{"absent"}}), "")
	must(t, w.save("issues/d/issue.yaml", issue{ID: "d", Title: "test", Actual: "empty"}))
	elsewhere := t.TempDir()
	primary := s.file(meta + "/issues/d/draft.md")
	write(t, primary, "old")
	draft := draftArgs{ID: "d", Content: "revised"}
	alt := s.file(meta + "/issues/d/draft-" + digest([]byte(draft.Content))[:12] + ".md")
	linkDir(t, elsewhere, alt)
	_, e = issueDraft(w, draft)
	wantError(t, e, "链接")
	if content(t, primary) != "old" {
		t.Fatal("original draft changed")
	}
	must(t, os.Rename(primary, primary+".orig"))
	linkDir(t, elsewhere, primary)
	_, e = issueDraft(w, draft)
	wantError(t, e, "链接")
	issues := s.file(meta + "/issues")
	must(t, os.Rename(issues, issues+".saved"))
	linkDir(t, elsewhere, issues)
	_, e = w.issues()
	wantError(t, e, "链接")

	p := s.file("docs/research/report/调研.md")
	write(t, p, "manual")
	backup := s.file(meta + "/history/research")
	if exists(backup) {
		must(t, os.Rename(backup, backup+".orig"))
	}
	linkDir(t, elsewhere, backup)
	_, e = research(w, researchArgs{Topic: "report", Content: "new", Expected: digest([]byte("manual"))})
	wantError(t, e, "链接")
	if content(t, p) != "manual" {
		t.Fatal("changed original before backup")
	}
	wantError(t, saveTextVersion(elsewhere, []byte("backup")), "非普通")
	entries, e := os.ReadDir(elsewhere)
	must(t, e)
	if len(entries) > 0 {
		t.Fatal("wrote outside the workspace")
	}
}
