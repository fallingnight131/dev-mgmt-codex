package dm

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmptyEnvironmentAssignments(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		key := "SERVICE_API_KEY= \t" + nl
		empty := key + "SERVICE_ENDPOINT_URL=" + nl
		if secret.MatchString(empty) || scrub([]byte(empty)) != strings.TrimSpace(empty) {
			t.Fatal("empty assignment consumed the next variable name")
		}
		real := sampleAssignment + "synthetic-password"
		if got := secret.FindString(key + real); got != real {
			t.Fatal("a credential on the second line must be detected on that line")
		}
		for _, v := range []string{sampleAssignment + " \t'synthetic-password'", "client_secret:\n  \"example-value\"", sampleAssignment + nl + " \"example-value\""} {
			if !secret.MatchString(v) {
				t.Fatal("missed a populated assignment")
			}
		}
	}
}

func TestSecretOccurrenceReview(t *testing.T) {
	s := lab(t)
	p := s.repo("demo", "main")
	g := at(p)
	w := s.workspace("lead")
	name := "mock.txt"
	path := filepath.Join(p, name)
	value := sampleAssignment + "dummy-example"
	write(t, path, value+"\n")
	gitTest(t, p, "add", name)
	gitTest(t, p, "commit", "-qm", "baseline")
	base := gitTest(t, p, "rev-parse", "HEAD")
	newScan := func() *commitScan { return newCommitScan(base, commitArgs{}, []string{name}) }
	scan := newScan()
	data := []byte("\r\n" + value + "\r\n" + value + "\r\n" + value + "-changed\r\n")
	must(t, scan.inspect(g, name, data))
	must(t, scan.inspect(g, name, []byte(strings.ReplaceAll(string(data), "\r\n", "\n"))))
	f := scan.findings
	if len(f) != 3 || f[0].Line != 2 || f[0].Status != "historical" || f[1].Status != "added" || f[2].Status != "added" || f[0].ID == f[1].ID {
		t.Fatal(f)
	}
	review := []secretDecision{
		{f[0].ID, "unchanged", "核对历史模拟数据未变，未用于任何真实服务", false},
		{f[1].ID, "false_positive", "用户确认第二个场景复用了无效占位符", true},
		{f[2].ID, "false_positive", "用户确认新增失败用例使用无效值", true},
	}
	must(t, scan.check(review, true))
	wantError(t, scan.check(review[:2], true), "SECRET_REVIEW_REQUIRED")
	wantError(t, scan.check(append(review, review[0]), true), "INVALID")
	wantError(t, scan.check(append(review, secretDecision{ID: "unused", Reason: "未使用的决定"}), true), "CHANGED")
	for _, bad := range []secretDecision{{f[0].ID, "false_positive", "不能混用状态", true}, {f[0].ID, "unchanged", "已检查", false}} {
		wantError(t, scan.check(append([]secretDecision{bad}, review[1:]...), true), "INVALID")
	}
	review[1].Confirmed = false
	wantError(t, scan.check(review, true), "INVALID")
	review[1].Decision = "unchanged"
	wantError(t, scan.check(review, true), "INVALID")
	for _, op := range []string{"ls-tree", "cat-file"} {
		wantError(t, newScan().inspect(rejectGit(t, w, 1, op).git(p), name, data), errInterrupted.Error())
	}
	renamed := newScan()
	must(t, renamed.inspect(g, "another.txt", []byte(value)))
	if renamed.findings[0].Status != "added" || renamed.findings[0].ID == f[0].ID {
		t.Fatal("path change inherited review")
	}
	wantError(t, newScan().inspectFile(g, name, p), "普通文件")
	if e := newScan().inspectFile(g, name, path+".missing"); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}

func TestSecretHardBlocks(t *testing.T) {
	for _, content := range []string{
		"-----BEGIN " + "RSA PRIVATE KEY-----",
		"ghp_" + strings.Repeat("a", 24),
		"Authorization: " + "Bearer " + "glpat-" + strings.Repeat("f", 21),
		"\x00" + sampleAssignment + "not-a-real-value",
	} {
		scan := newCommitScan("", commitArgs{}, nil)
		must(t, scan.inspect(git{}, "fixture.txt", []byte(content)))
		if len(scan.findings) != 1 || scan.findings[0].Status != "blocked" {
			t.Fatal(scan.findings)
		}
		wantError(t, scan.check([]secretDecision{{scan.findings[0].ID, "false_positive", "即使填写理由也不能放行", true}}, true), "SECRET_BLOCKED")
	}
}

func TestHistoricalRedactionFixture(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	p := s.tree("1", "web")
	w := s.workspace("dev-1")
	config, name := ".env.example", "src/clients/source_mcp.rs"
	const dummy = "synthetic-invalid-token"
	line := "let msg = \"timeout; Authorization: " + "Bearer " + dummy + ";\";\n"
	source := "#[cfg(test)]\nfn check(){\n" + line + "}\n"
	write(t, filepath.Join(p, name), source)
	write(t, filepath.Join(p, config), "SERVICE_API_KEY=\nSERVICE_ENDPOINT_URL=\n")
	gitTest(t, p, "add", name, config)
	gitTest(t, p, "commit", "-qm", "fixture")
	base := gitTest(t, p, "rev-parse", "HEAD")
	for i, staged := range []bool{false, true} {
		source = "// additional diagnostics\n" + source
		write(t, filepath.Join(p, name), source)
		write(t, filepath.Join(p, config), strings.Repeat("# empty\n", i+1)+"SERVICE_API_KEY=\nSERVICE_ENDPOINT_URL=\n")
		in := commitRequest()
		in.Files = []string{config, name}
		if staged {
			gitTest(t, p, "add", name, config)
			in.Files, in.Staged = nil, true
		}
		idx := gitTest(t, p, "write-tree")
		in.Review = textCommitReview(t, w, "1", "web", name, staged)
		in.Review.Remaining = nil
		in.Review.Tests = []testReview{{name, "诊断错误脱敏", "保留对报错中认证头的清除检查"}}
		got, err := gitCommit(w, in)
		if i == 0 {
			wantError(t, err, "SECRET_REVIEW_REQUIRED")
		} else {
			must(t, err)
		}
		f := got.(Object)["findings"].([]secretFinding)
		if len(f) != 1 || f[0].File != name || f[0].Kind != "authorization" || f[0].Line != 4+i || f[0].Status != "historical" {
			t.Fatal(f)
		}
		report, e := json.Marshal(got)
		must(t, e)
		if strings.Contains(string(report), dummy) || gitTest(t, p, "write-tree") != idx || gitTest(t, p, "rev-parse", "HEAD") != base {
			t.Fatal("leak or side effect while awaiting review")
		}
		if i == 0 {
			in.Review.Secrets = []secretDecision{{f[0].ID, "unchanged", "基线中的模拟报错仅检查日志脱敏，内容逐字相同", false}}
		}
		got, err = gitCommit(w, in)
		must(t, err)
		in.Confirm, in.Plan = true, got.(Object)["plan"].(string)
		got, err = gitCommit(w, in)
		must(t, err)
		base = got.(Object)["commit"].(string)
		rec := content(t, s.file(meta+"/tasks/1/commits/web/"+base+".yaml"))
		if !strings.Contains(rec, f[0].ID) || strings.Contains(rec, dummy) || gitTest(t, p, "show", "HEAD:"+name) != strings.TrimSpace(source) {
			t.Fatal("incomplete or unsafe receipt, or changed fixture")
		}
	}
}

func TestSecretDecisionBindsIndexAndPlan(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	w := s.workspace("dev-1")
	path := filepath.Join(dir, "main.txt")
	save := func(value string) {
		write(t, path, sampleAssignment+value)
		gitTest(t, dir, "add", "main.txt")
		write(t, path, "only in working copy")
	}
	save("synthetic-value-one")
	request := func() Object {
		return Object{"id": "1", "repo": "web", "staged": true, "review": textCommitReview(t, w, "1", "web", "main.txt", true), "executor": "native", "native_authorized": true,
			"title": "test(web): 添加无效登录样例", "body": "用于校验拒绝无效输入。", "verification": "核对样例只用于模拟无效输入"}
	}
	finding := func(in Object) string {
		r := s.refused("dev-1", "git commit", in, "SECRET_REVIEW_REQUIRED")
		data := r["data"].(Object)
		findings := data["findings"].([]any)
		if len(findings) != 1 || data["plan"] != nil || findings[0].(Object)["status"] != "added" {
			t.Fatal("unexpected findings")
		}
		raw, err := json.Marshal(r)
		must(t, err)
		if strings.Contains(string(raw), "synthetic-value") {
			t.Fatal("exposed value")
		}
		return findings[0].(Object)["id"].(string)
	}
	in := request()
	id := finding(in)
	rev := in["review"].(commitReview)
	rev.Secrets = []secretDecision{{id, "false_positive", "无效输入样例，用户已对照本组内容核实", false}}
	in["review"] = rev
	s.refused("dev-1", "git commit", in, "SECRET_REVIEW_INVALID")
	rev.Secrets[0].Confirmed = true
	rev.Secrets[0].Reason = sampleAssignment + "sensitive-text"
	s.refused("dev-1", "git commit", in, "脱敏")
	rev.Secrets[0].Reason = "确认仅用于本次无效输入测试"
	before := s.ok("dev-1", "git commit", in)
	save("synthetic-value-two")
	in["plan"], in["confirm"] = before["plan"], true
	s.refused("dev-1", "git commit", in, "REVIEW_CHANGED")
	in = request()
	updatedID := finding(in)
	if id == updatedID {
		t.Fatal("same ID for a new value")
	}
	current := in["review"].(commitReview)
	current.Secrets = rev.Secrets
	in["review"] = current
	s.refused("dev-1", "git commit", in, "SECRET_REVIEW_REQUIRED")
	current.Secrets[0].ID = updatedID
	preview := s.ok("dev-1", "git commit", in)
	in["plan"], in["confirm"] = preview["plan"], true
	current.Secrets[0].Reason = "另一个用途的说明"
	s.refused("dev-1", "git commit", in, "PLAN_CHANGED")
	current.Secrets[0].Reason = "确认仅用于本次无效输入测试"
	ready := s.ok("dev-1", "git commit", in)
	sha := externalCommit(t, ready)
	done := s.ok("dev-1", "git commit-record", Object{"id": "1", "repo": "web", "plan": ready["plan"], "confirm": true, "commit": sha})
	if done["commit"] != sha || content(t, path) != "only in working copy" {
		t.Fatal("lost unstaged contents")
	}
	record := content(t, s.file(meta+"/tasks/1/commits/web/"+sha+".yaml"))
	if !strings.Contains(record, "false_positive") || strings.Contains(record, "synthetic-value") {
		t.Fatal("unredacted receipt")
	}
}

func TestCleanFilterAndProtectedSecrets(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	w := s.workspace("dev-1")
	in := commitRequest()
	write(t, filepath.Join(dir, "main.txt"), "clean worktree")
	in.Review = textCommitReview(t, w, "1", "web", "main.txt", false)
	// Model a clean filter that introduces a credential when staging.
	filter := func(*exec.Cmd) ([]byte, error) { return []byte(sampleAssignment + "synthetic-filter"), nil }
	v := interceptGit(t, w, 1, filter, "cat-file", "blob")
	got, e := gitCommit(v, in)
	wantError(t, e, "SECRET_REVIEW_REQUIRED")
	if got.(Object)["findings"].([]secretFinding)[0].Status != "added" {
		t.Fatal(got)
	}
	write(t, filepath.Join(dir, ".env"), "private file")
	in.Files = []string{".env"}
	in.Review = textCommitReview(t, w, "1", "web", ".env", false)
	in.Review.Secrets = []secretDecision{{"unrelated", "false_positive", "不能覆盖敏感路径保护", true}}
	_, e = gitCommit(w, in)
	wantError(t, e, "保护文件")
	write(t, filepath.Join(dir, "main.txt"), sampleAssignment+"synthetic-new-value")
	in.Files = []string{"main.txt"}
	in.Review = textCommitReview(t, w, "1", "web", "main.txt", false)
	guarded := *w
	guarded.gitOutput = func(cmd *exec.Cmd) ([]byte, error) {
		if gitArgs(cmd)[0] == "add" {
			t.Fatal("unreviewed input reached the object database")
		}
		return w.gitOutput(cmd)
	}
	_, e = gitCommit(&guarded, in)
	wantError(t, e, "SECRET_REVIEW_REQUIRED")
	_, e = gitCommit(rejectGit(t, w, 1, "ls-tree"), in)
	wantError(t, e, errInterrupted.Error())
}
