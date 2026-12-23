package dm

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCommitRouting(t *testing.T) {
	for _, prompt := range []string{"提交", "提交后推送", "帮我提交一下当前代码", "把未提交的代码整理一下再提交并推送", "拆分成几个提交", "提交「产品选型」的修改", "Please git commit the staged changes", "COMMIT and push", "授权你用原生 Git 把剩下的文件分组提交，先不推送"} {
		if !mentionsCommitRequest(prompt) {
			t.Errorf("missed %q", prompt)
		}
	}
	for _, prompt := range []string{"先不要提交", "先别 git commit", "只推送", "提交表单", "如何提交", "看下未提交的改动", "查询提交记录", "提交前有什么检查", "他说“提交一下”是什么意思", "收到提交指令以后先做什么", "don't commit", "git log", "explain the commit message", "show last commit", "commitment"} {
		if mentionsCommitRequest(prompt) {
			t.Errorf("unrelated %q", prompt)
		}
	}
	s := lab(t)
	setupRepos(s)
	t.Chdir(s.dir)
	event := Object{"hook_event_name": "UserPromptSubmit", "cwd": s.dir, "session_id": "lead", "turn_id": "prepare", "prompt": "帮我提交代码 PRIVATE"}
	if h := hookTest(t, event); h != commitHint || !strings.Contains(h, "git precommit") || strings.Contains(h, "PRIVATE") {
		t.Fatal(h)
	}
	event["prompt"] = "授权你用原生 Git 分组提交，先不推送"
	if h := hookTest(t, event); !strings.Contains(h, "原生 Git") || !strings.Contains(h, "git commit-record") || !strings.Contains(h, "不自动推送") {
		t.Fatal(h)
	}
	event["prompt"] = "启动后提交"
	if h := hookTest(t, event); !strings.Contains(h, dispatchHint) || !strings.Contains(h, commitHint) {
		t.Fatal(h)
	}
	event["session_id"] = "unknown"
	if h := hookTest(t, event); h != "" {
		t.Fatal(h)
	}
}

func TestCommitInventory(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	save := func(name, body string) { write(t, filepath.Join(dir, name), body) }
	save("old_test.py", "def test_old(): pass\n")
	gitTest(t, dir, "add", "old_test.py")
	gitTest(t, dir, "commit", "-m", "base fixture")
	gitTest(t, dir, "rm", "old_test.py")
	save("main.txt", "#[cfg(test)]\nmod tests {\n  #[test]\n  fn check() { assert!(true); }\n}\n")
	gitTest(t, dir, "add", "main.txt")
	save("main.txt", "base")
	save("logic.rs", "fn value()->u8{1}\n")
	gitTest(t, dir, "add", "logic.rs")
	save("logic.rs", "fn value()->u8{1}\n#[test]\nfn check(){assert_eq!(1,value());}\n")
	save("tmp/check.py", "temporary local script")
	save("含 空格.rs", "fn choose() { dbg!(42); }\n")
	save("lib.rs", "#[tokio::test]\nasync fn check() {\nlet source = include_str!(\"lib.rs\");\nassert!(source.contains(\"check\"));\n}\n")
	save("web/component.spec.ts", "it.only('label', () => expect(true).toBe(true))")
	save("tests/smoke.py", "def test_open():\n    assert True\n")
	save("data.bin", "\x00binary")
	save("local.log", "logs")
	save(".env", sampleAssignment+"private-known-string")
	save("notes.txt", "content stays private")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	idx := gitTest(t, dir, "write-tree")
	args := Object{"id": "1", "repo": "web"}
	s.refused("lead", "git precommit", args, "WRITER_MISMATCH")
	out := s.ok("dev-1", "git precommit", args)
	data, e := json.Marshal(out)
	must(t, e)
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "assert!") {
		t.Fatal("raw content in inventory")
	}
	var v commitInventory
	must(t, decode(data, &v))
	if v.Policy != (commitPolicy{true, true, "auto"}) || v.Head != head || v.Scope == "" || v.Branch == "" {
		t.Fatal(v)
	}
	expect := func(name, idx, work, hint string, tests, protected bool) {
		t.Helper()
		f := v.Changes[name]
		if f == nil || f.Index != idx || f.Worktree != work || f.Tests != tests || f.Protected != protected || hint != "" && !slices.Contains(f.Hints, hint) {
			t.Errorf("%s: %+v", name, f)
		}
	}
	expect("main.txt", "M", "M", "test_quality", true, false)
	expect("old_test.py", "D", "", "", true, false)
	expect("logic.rs", "A", "M", "", true, false)
	expect("tmp/check.py", "", "?", "temporary", false, false)
	if !v.Changes["main.txt"].IndexTests || !v.Changes["old_test.py"].IndexTests || v.Changes["logic.rs"].IndexTests {
		t.Fatal("mixed staged and unstaged tests")
	}
	expect("含 空格.rs", "", "?", "debug", false, false)
	expect("lib.rs", "", "?", "test_quality", true, false)
	expect("web/component.spec.ts", "", "?", "test_quality", true, false)
	expect("tests/smoke.py", "", "?", "test_quality", true, false)
	expect("data.bin", "", "?", "large_or_binary", false, false)
	expect(".env", "", "?", "", false, true)
	expect("local.log", "", "?", "", false, true)
	expect("notes.txt", "", "?", "", false, false)
	if gitTest(t, dir, "write-tree") != idx || gitTest(t, dir, "rev-parse", "HEAD") != head || s.ok("dev-1", "git precommit", args)["scope"] != v.Scope {
		t.Fatal("inventory mutated state")
	}
	save("notes.txt", "content changed")
	if s.ok("dev-1", "git precommit", args)["scope"] == v.Scope {
		t.Fatal("untracked edit was not bound")
	}
}

func TestCommitReviewGroups(t *testing.T) {
	v := commitInventory{Scope: "state", Policy: commitPolicy{true, true, "auto"}, Changes: map[string]*commitChange{
		"src": {Worktree: "M"}, "spec": {Index: "A", Worktree: "M", Tests: true, IndexTests: true}, "more": {Worktree: "?"}, ".env": {Protected: true},
	}}
	cases := testReview{"spec", "跨页时重复表头", "断言第二页首行单元格与原表头一致，能发现漏行"}
	next := reviewGroup{"next", []string{"more"}, "独立的导入修复"}
	keep := reviewGroup{"keep", []string{"src", "spec"}, "仅提交暂存，保留源文件和尚未暂存的用例"}
	review := commitReview{Scope: "state", Cleanup: "删除用于查看页码的调试输出", Tests: []testReview{cases}, Split: "导出逻辑与跨页回归共同回退", Remaining: []reviewGroup{next}}
	full := []string{"src", "spec"}
	must(t, v.validate(review, full, false))
	for _, tc := range []struct {
		change func(*commitReview)
		err    string
	}{
		{func(r *commitReview) { r.Scope = "wrong" }, "REVIEW_CHANGED"},
		{func(r *commitReview) { r.Cleanup = "已检查。" }, "cleanup"},
		{func(r *commitReview) { r.Split = "single" }, "split"},
		{func(r *commitReview) { r.Tests = nil }, "spec"},
		{func(r *commitReview) { r.Tests = []testReview{cases, cases} }, "tests"},
		{func(r *commitReview) { r.Tests = []testReview{{"more", "case", "reason"}} }, "tests"},
		{func(r *commitReview) { r.Tests = []testReview{{"spec", "", cases.Evidence}} }, "tests"},
		{func(r *commitReview) { r.Tests = []testReview{{"spec", cases.Cases, "测试通过"}} }, "tests"},
		{func(r *commitReview) { r.Remaining = nil }, "1 个"},
		{func(r *commitReview) { r.Remaining = []reviewGroup{next, next} }, "重复"},
		{func(r *commitReview) { r.Remaining = []reviewGroup{{"keep", []string{"spec"}, "保留"}} }, "重复"},
		{func(r *commitReview) { r.Remaining = []reviewGroup{{"drop", []string{"more"}, "清除"}} }, "remaining"},
		{func(r *commitReview) { r.Remaining = []reviewGroup{{"keep", []string{"more"}, ""}} }, "remaining"},
		{func(r *commitReview) { r.Remaining = []reviewGroup{{"next", nil, "第二组"}} }, "remaining"},
	} {
		r := review
		tc.change(&r)
		wantError(t, v.validate(r, full, false), tc.err)
	}
	for _, name := range []string{"unknown", ".env", "src"} {
		wantError(t, v.validate(review, []string{name}, true), "范围")
	}
	wantError(t, v.validate(review, []string{"spec"}, true), "2 个")
	review.Remaining = append(review.Remaining, keep)
	must(t, v.validate(review, []string{"spec"}, true))
	withoutTests := review
	withoutTests.Tests = nil
	wantError(t, v.validate(withoutTests, []string{"spec"}, true), "review.tests")
	v.Changes["spec"].IndexTests = false
	must(t, v.validate(withoutTests, []string{"spec"}, true))
	v.Policy.Split = "single"
	wantError(t, v.validate(review, []string{"spec"}, true), "single")
	review.Remaining[0].Action = "keep"
	must(t, v.validate(review, []string{"spec"}, true))
}

func TestCommitSplitAndKeep(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	save := func(name, body string) { write(t, filepath.Join(dir, name), body) }
	save("personal.txt", "already staged")
	gitTest(t, dir, "add", "personal.txt")
	save("personal.txt", "work in progress")
	save("export.py", "def header(rows): return rows[0]\n")
	save("test_export.py", "from export import header\ndef test_header():\n    assert header([[1], [2]]) == [1]\n")
	save("importer.py", "def trim(name): return name.strip()\n")
	save("test_importer.py", "from importer import trim\ndef test_trim():\n    assert trim(' name ') == 'name'\n")
	save(".env", "local settings")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	inspect := func() string {
		return s.ok("dev-1", "git precommit", Object{"id": "1", "repo": "web"})["scope"].(string)
	}
	keep := reviewGroup{"keep", []string{"personal.txt"}, "用户未要求提交的个人笔记，保留两层改动"}
	imp := []string{"importer.py", "test_importer.py"}
	review := commitReview{Scope: inspect(), Cleanup: "导出路径只保留首行读取，无临时打印和模拟分支", Split: "读取表头及其回归用例一起回退，导入修复独立", Remaining: []reviewGroup{{"next", imp, "导入清理与导出逻辑互不依赖"}, keep}}
	in := Object{"id": "1", "repo": "web", "title": "feat(export): 读取第一行表头", "body": "保留原列顺序并验证多行输入。", "files": []string{"export.py", "test_export.py"}, "verification": "已核对两行输入，返回值为首行", "review": review}
	s.refused("dev-1", "git commit", in, "test_export.py")
	review.Tests = []testReview{{"test_export.py", "test_header", "给定两行，检查真实返回值是第一行，能捕获取末行错误"}}
	in["review"] = review
	first := s.ok("dev-1", "git commit", in)
	in["confirm"], in["plan"] = true, first["plan"]
	review.Split = "变更拆分依据应让计划过期"
	in["review"] = review
	s.refused("dev-1", "git commit", in, "PLAN_CHANGED")
	review.Split = "读取表头及其回归用例一起回退，导入修复独立"
	in["review"] = review
	save("importer.py", "def trim(name): return name.strip(' ')\n")
	s.refused("dev-1", "git commit", in, "REVIEW_CHANGED")
	if gitTest(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal("stale review committed")
	}
	save("importer.py", "def trim(name): return name.strip()\n")
	sha := s.ok("dev-1", "git commit", in)["commit"].(string)
	if files := gitTest(t, dir, "diff", "--name-only", head, sha); files != "export.py\ntest_export.py" {
		t.Fatal(files)
	}
	receipt := content(t, s.file(meta+"/tasks/1/commits/web/"+sha+".yaml"))
	if !strings.Contains(receipt, "test_header") || !strings.Contains(receipt, "next") || strings.Contains(receipt, "local settings") {
		t.Fatal("incorrect review receipt")
	}
	in["files"], in["title"], in["body"], in["confirm"] = imp, "fix(import): 清除名字两端空格", "保留名字中间空格。", false
	review = commitReview{Scope: inspect(), Cleanup: "导入仅清理外层空格，保留中间空格", Tests: []testReview{{"test_importer.py", "test_trim", "检查去除两端空格后的实际返回值，覆盖原有失败路径"}}, Split: "导入修复与两端空格回归一起提交", Remaining: []reviewGroup{keep}}
	in["review"], in["verification"] = review, "核对带空格输入可返回去空格后的名字"
	second := s.ok("dev-1", "git commit", in)
	in["confirm"], in["plan"] = true, second["plan"]
	end := s.ok("dev-1", "git commit", in)["commit"].(string)
	if files := gitTest(t, dir, "diff", "--name-only", sha, end); files != "importer.py\ntest_importer.py" {
		t.Fatal(files)
	}
	if gitTest(t, dir, "show", ":personal.txt") != "already staged" || content(t, filepath.Join(dir, "personal.txt")) != "work in progress" || content(t, filepath.Join(dir, ".env")) != "local settings" {
		t.Fatal("other edits lost")
	}
}

func TestCommitPrecommitPolicies(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	w := s.workspace("dev-1")
	c, e := w.catalog()
	must(t, e)
	r := c.Repos["web"]
	settings := map[string]any{"cleanup_before_commit": false, "verify_before_commit": false, "split_strategy": "single"}
	r.Overrides = map[string]map[string]any{"commit": settings}
	c.Repos["web"] = r
	must(t, w.save("repositories.yaml", c))
	a := precommitArgs{"1", "web"}
	write(t, filepath.Join(dir, "main.txt"), "updated")
	got, e := precommit(w, a)
	must(t, e)
	v := got.(commitInventory)
	if v.Policy != (commitPolicy{false, false, "single"}) {
		t.Fatal(v)
	}
	in := commitRequest()
	in.Verification = ""
	in.Review = commitReview{Scope: v.Scope, Split: "仓库约定单个提交，只有一处文案变更"}
	_, e = gitCommit(w, in)
	must(t, e)
	in.Review.Cleanup = sampleAssignment + "sensitive-sample"
	_, e = gitCommit(w, in)
	wantError(t, e, "脱敏")
	in.Review.Cleanup = ""
	settings["cleanup_before_commit"] = true
	must(t, w.save("repositories.yaml", c))
	_, e = gitCommit(w, in)
	wantError(t, e, "REVIEW_CHANGED")
	settings["split_strategy"] = "bad"
	must(t, w.save("repositories.yaml", c))
	_, e = precommit(w, a)
	wantError(t, e, "split_strategy")
	_, e = gitCommit(w, in)
	wantError(t, e, "split_strategy")
	w.Config.Commit.Split = "bad"
	_, e = w.commitChecks(repository{})
	wantError(t, e, "split_strategy")
}

func TestCommitPrecommitFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	w := s.workspace("dev-1")
	a := precommitArgs{"1", "web"}
	_, e := precommit(w, precommitArgs{"missing", "web"})
	wantError(t, e, "")
	write(t, filepath.Join(dir, "main.txt"), "updated")
	in := commitRequest()
	in.Review = textCommitReview(t, w, "1", "web", "main.txt", false)
	for _, prefix := range [][]string{{"ls-files", "-u"}, {"rev-parse", "--quiet"}, {"diff", "--no-renames"}, {"ls-files", "--others"}} {
		_, e = precommit(rejectGit(t, w, 1, prefix...), a)
		wantError(t, e, errInterrupted.Error())
	}
	_, e = gitCommit(rejectGit(t, w, 1, "ls-files", "--others"), in)
	wantError(t, e, errInterrupted.Error())
	_, e = precommit(rejectGit(t, w, 3, "diff", "--no-renames"), a)
	wantError(t, e, errInterrupted.Error())
	bad := func(value string, prefix ...string) (commitInventory, error) {
		g := interceptGit(t, w, 1, func(*exec.Cmd) ([]byte, error) { return []byte(value), nil }, prefix...).git(dir)
		return g.commitInventory(a, "", "", commitPolicy{})
	}
	_, e = bad("unexpected\x00", "diff")
	wantError(t, e, "无法识别")
	_, e = bad("vanished\x00", "ls-files", "--others")
	if !os.IsNotExist(e) {
		t.Fatalf("expected missing path, got %v", e)
	}
	v, e := bad("../outside\x00.git\x00", "ls-files", "--others")
	must(t, e)
	if !v.Changes["../outside"].Protected || !v.Changes[".git"].Protected {
		t.Fatal(v)
	}
	_, e = bad("ghp_"+"invalid_dummy_name_00000000.log\x00", "ls-files", "--others")
	wantError(t, e, "路径含疑似秘密")
	_, e = (&commitChange{Worktree: "?"}).inspectWorktree(filepath.Join(dir, "vanished"))
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	_, e = (&commitChange{Worktree: "?"}).inspectWorktree(dir)
	wantError(t, e, "")
	// Neither a new nor an existing placeholder authorizes avoiding the scan.
	write(t, filepath.Join(dir, "tests", "mock.py"), sampleAssignment+"dummy-private-string")
	gitTest(t, dir, "add", "tests/mock.py")
	gitTest(t, dir, "commit", "-m", "test fixture")
	write(t, filepath.Join(dir, "tests", "mock.py"), sampleAssignment+"dummy-private-string\nassert run() == 1\n")
	gitTest(t, dir, "add", "tests/mock.py")
	in.Files, in.Staged = nil, true
	in.Review = textCommitReview(t, w, "1", "web", "tests/mock.py", true)
	_, e = gitCommit(w, in)
	wantError(t, e, "review.tests")
	in.Review.Tests = []testReview{{"tests/mock.py", "mock", "执行 run 并核实返回码，历史模拟值仍需单独检查"}}
	_, e = gitCommit(w, in)
	wantError(t, e, "疑似秘密")
	if strings.Contains(e.Error(), "dummy-private-string") {
		t.Fatal("leaked fixture")
	}
}
