package dm

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestFlexibleCommitSelection(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	save := func(name, body string) { write(t, filepath.Join(dir, name), body) }
	save("main.txt", "stage")
	gitTest(t, dir, "add", "main.txt")
	save("main.txt", "work")
	save("example_test.go", "package x")
	save("extra", "pending")
	a := Object{"id": "1", "repo": "web", "files": []string{"example_test.go"}}
	s.fail("dev-1", "git inspect-commit", mapsWith(a, "confirm", true))
	info := s.ok("dev-1", "git inspect-commit", a)
	if info["plan"] != nil || len(info["remaining"].([]any)) != 2 {
		t.Fatal(info)
	}
	a["title"] = "test(web): 添加用例"
	p := s.ok("dev-1", "git commit", a)
	a["confirm"] = true
	a["plan"] = p["plan"]
	save("extra", "unrelated")
	result := s.ok("dev-1", "git commit", a)
	if result["tree"] != info["tree"] || gitTest(t, dir, "show", ":main.txt") != "stage" || content(t, filepath.Join(dir, "main.txt")) != "work" {
		t.Fatal("partial staging changed")
	}
	b := Object{"id": "1", "repo": "web", "staged": true, "title": "fix(web): 更新应用"}
	p = s.ok("dev-1", "git commit", b)
	if len(p["remaining"].([]any)) != 2 {
		t.Fatal(p)
	}
	gitTest(t, dir, "add", "extra")
	b["plan"], b["confirm"] = p["plan"], true
	s.refused("dev-1", "git commit", b, "PLAN_CHANGED")
	s.fail("dev-1", "git inspect-commit", mapsWith(a, "confirm", false))
	// A project with an explicit body requirement keeps it.
	cfg := s.file(meta + "/workspace.yaml")
	write(t, cfg, strings.Replace(content(t, cfg), "require_body: false", "require_body: true", 1))
	s.refused("dev-1", "git commit", b, "正文")
}
func TestPreviewAndCommitShareReviewedMatches(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	path := filepath.Join(dir, "main.txt")
	fixture := sampleAssignment + "mock-value-00000"
	write(t, path, fixture+"\n")
	gitTest(t, dir, "commit", "-am", "old fixture")
	write(t, path, "intro\n"+fixture+"\n")
	a := Object{"id": "1", "repo": "web", "files": []string{"main.txt"}}
	query := func() Object { return s.ok("ops", "git review-secrets", a) }
	s.fail("ops", "git review-secrets", mapsWith(a, "files", []string{".env"}))
	s.fail("ops", "git review-secrets", mapsWith(a, "files", []string{}))
	s.fail("ops", "git review-secrets", mapsWith(a, "files", []string{"../x"}))
	s.fail("ops", "git review-secrets", mapsWith(a, "files", []string{"missing"}))
	s.fail("ops", "git review-secrets", mapsWith(a, "repo", "bogus"))
	s.fail("ops", "git review-secrets", mapsWith(a, "id", "missing"))
	s.fail("unknown", "git review-secrets", a)
	s.fail("dev-1", "task snapshot", Object{"id": "1"})
	view := query()
	id := view["findings"].([]any)[0].(Object)["id"]
	update := mapsWith(a, "confirm", true)
	s.fail("ops", "git review-secrets", update)
	update["plan"] = view["plan"]
	s.fail("ops", "git review-secrets", update)
	update["decisions"] = []Object{{"id": id, "decision": "unchanged", "reason": "已核实为历史模拟数据"}}
	w := s.workspace("ops")
	r := matchReviewArgs{ID: "1", Repo: "web", Files: []string{"main.txt"}, Confirm: true, Plan: view["plan"].(string), Decisions: []secretDecision{{ID: id.(string), Decision: "unchanged", Reason: "已核实为历史模拟数据"}}}
	_, err := reviewSecrets(rejectRecord(t, w, "local/content-reviews/", 1), r)
	wantError(t, err, errInterrupted.Error())
	s.bind("otherdev", "1")
	_, err = reviewSecrets(s.workspace("otherdev"), r)
	wantError(t, err, "负责人")
	brokenRecord(t, w, "local/content-reviews/1/web.yaml", func() error { _, err := reviewSecrets(w, r); return err })
	s.fail("dev-1", "task snapshot", Object{"id": "1"})
	s.ok("ops", "git review-secrets", update)
	if query()["reviewed"].(Object)[id.(string)] != true {
		t.Fatal("approval not recognized")
	}
	s.ok("dev-1", "task snapshot", Object{"id": "1"})
	s.ok("dev-1", "git inspect-commit", a)
	write(t, path, "changed\n"+fixture+"\n"+fixture+"\n")
	s.fail("ops", "git review-secrets", update)
	s.fail("dev-1", "task snapshot", Object{"id": "1"})
	s.fail("dev-1", "git inspect-commit", a)
	b, _ := json.Marshal(query())
	if strings.Contains(string(b), "mock-value") {
		t.Fatal("leak")
	}
	write(t, path, "changed\n"+fixture+"\n")
	s.ok("dev-1", "git inspect-commit", a)
}
