package dm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestMain delegates the gh and glab copies in the temporary PATH here.
func fixtureAPI() int {
	args := os.Args[1:]
	if len(args) < 6 || args[0] != "api" || args[1] != "--hostname" || args[2] != "example.invalid" || args[3] != "--method" {
		return 2
	}
	if len(args) > 6 {
		var obj Object
		if len(args) != 8 || args[6] != "--input" || args[7] != "-" || json.NewDecoder(os.Stdin).Decode(&obj) != nil || obj["title"] != "示例" {
			return 2
		}
	}
	fmt.Print(os.Getenv("DM_TEST_API"))
	return 0
}

func fixtureTools(t *testing.T, names ...string) {
	t.Helper()
	bin := t.TempDir()
	exe, e := os.Executable()
	must(t, e)
	for _, tool := range names {
		file := tool
		if runtime.GOOS == "windows" {
			file += ".exe"
		}
		dest := filepath.Join(bin, file)
		must(t, copyNew(exe, dest))
		must(t, os.Chmod(dest, 0700))
	}
	t.Setenv("DM_TEST_TOOLS", "isolated")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tool := range names {
		p, e := exec.LookPath(tool)
		must(t, e)
		if !samePath(filepath.Dir(p), bin) {
			t.Fatalf("external %s not isolated", tool)
		}
	}
}

type platformFunc func(string, string, any, any) error

func (f platformFunc) call(method, path string, in, out any) error { return f(method, path, in, out) }
func platformRequest(kind string) forgeArgs {
	return forgeArgs{ID: "1", Repo: "web", Host: "example.invalid", Project: "team/project", Platform: kind, Account: "tester", Action: "create", Title: "示例", Body: "内容", Verification: "checked"}
}
func TestPlatformCLI(t *testing.T) {
	s := lab(t)
	fixtureTools(t, "gh", "glab")
	for _, kind := range []string{"github", "gitlab"} {
		cli := platformCLI{kind, "example.invalid", s.dir}
		t.Setenv("DM_TEST_API", "{\"ok\":true}")
		var got Object
		must(t, cli.call("POST", "example", Object{"title": "示例"}, &got))
		if got["ok"] != true {
			t.Fatal("bad response")
		}
		wantError(t, cli.call("POST", "example", make(chan int), &got), "")
		t.Setenv("DM_TEST_API", "not json")
		wantError(t, cli.call("GET", "example", nil, &got), "未识别")
		cli.host = "other.invalid"
		wantError(t, cli.call("GET", "example", nil, &got), "调用失败")
	}
}
func TestForgeBindings(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("lead")
	p := s.file("repos/web")
	g := w.git(p)
	fixtureTools(t, "gh", "glab")
	a := platformRequest("github")
	_, e := platformRoot(forgeArgs{})
	wantError(t, e, "明确")
	for _, project := range []string{"team", "org/a/b", "team/.."} {
		b := a
		b.Project = project
		_, e := platformRoot(b)
		wantError(t, e, "路径")
	}
	for _, bad := range []string{"git://example.invalid/team/project", "no-host", "https://example.invalid/team/project?bad", "https://example.invalid/wrong"} {
		if remoteMatches(bad, a) {
			t.Fatal("accepted remote", bad)
		}
	}
	if !remoteMatches("ssh://git@example.invalid/team/project.git", a) {
		t.Fatal("missed SSH remote")
	}
	d := delivery{Platform: "github", PushRemote: "source", TargetRemote: "origin", Source: "feat/1", Target: "main"}
	_, e = w.forge(forgeArgs{}, g, d, false)
	wantError(t, e, "明确")
	bad := a
	bad.Body = sampleAssignment + "fixture-only"
	_, e = w.forge(bad, g, d, false)
	wantError(t, e, "脱敏")
	bad = a
	bad.Platform = "gitlab"
	_, e = w.forge(bad, g, d, false)
	wantError(t, e, "登记")
	_, e = w.forge(a, g, d, false)
	wantError(t, e, "未登记")
	gitTest(t, p, "remote", "add", "origin", "https://example.invalid/team/project.git")
	gitTest(t, p, "remote", "add", "source", "https://example.invalid/team/other.git")
	_, e = w.forge(a, g, d, true)
	wantError(t, e, "跨项目")
	bad = a
	bad.Host = "other.invalid"
	_, e = w.forge(bad, g, d, false)
	wantError(t, e, "不匹配")
	t.Setenv("DM_TEST_API", "{}")
	_, e = w.forge(a, g, d, false)
	wantError(t, e, "登录身份")
	t.Setenv("DM_TEST_API", "bad")
	_, e = w.forge(a, g, d, false)
	wantError(t, e, "未识别")
	_, e = forgeIssue(s.workspace("other"), a)
	wantError(t, e, "")
	_, e = forgeIssue(w, a)
	wantError(t, e, "")
	s.ok("lead", "issue put", Object{"id": "1", "title": "题目", "actual": "缺陷"})
	bad = a
	bad.Repo = "unknown"
	_, e = forgeIssue(w, bad)
	wantError(t, e, "未登记")
	_, e = forgeIssue(w, a)
	wantError(t, e, "未登记")
	cat, e := w.catalog()
	must(t, e)
	r := cat.Repos["web"]
	r.Remote = "origin"
	cat.Repos["web"] = r
	must(t, w.save("repositories.yaml", cat))
	t.Setenv("DM_TEST_API", "{\"login\":\"tester\"}")
	plan, e := forgeIssue(w, a)
	must(t, e)
	if plan.(Object)["plan"] == nil {
		t.Fatal("missing issue plan")
	}
	bad = a
	bad.ID = "none"
	_, e = forgeReview(w, bad)
	wantError(t, e, "")
	_, e = forgeReview(s.workspace("ops"), a)
	wantError(t, e, "负责会话")
	bad = a
	bad.Repo = "missing"
	_, e = forgeReview(w, bad)
	wantError(t, e, "未登记")
	_, e = forgeReview(w, a)
	wantError(t, e, "推送记录")
	item := s.task("1")
	tr := item.Repos["web"]
	tr.Pushed = tr.Start
	must(t, item.save(w))
	_, e = forgeReview(w, a)
	wantError(t, e, "远端")
	d.PushRemote = "origin"
	tr.Delivery = d
	h, e := g.remoteHash("origin", true)
	must(t, e)
	tr.Remotes = map[string]string{"target": h, "push": h}
	tr.Pushed = strings.Repeat("1", 40)
	must(t, item.save(w))
	_, e = forgeReview(w, a)
	wantError(t, e, "未推送")
	tr.Pushed = tr.Start
	must(t, item.save(w))
	bad = a
	bad.Account = "someone"
	_, e = forgeReview(w, bad)
	wantError(t, e, "登录")
	mock := &forgeMock{head: tr.Pushed, target: "main"}
	var rec apiRecord
	must(t, mock.call("GET", "pulls/7", nil, &rec))
	data, e := json.Marshal(struct {
		apiRecord
		Login string
	}{rec, "tester"})
	must(t, e)
	t.Setenv("DM_TEST_API", string(data))
	a.Number = 7
	a.Action = "read"
	_, e = forgeReview(w, a)
	must(t, e)
	if s.task("1").Repos["web"].Review != rec.HTML {
		t.Fatal("read did not save verified review")
	}
}
func TestForgeReceiptBoundaries(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	f := forge{request: platformRequest("github")}
	f.request.Action = "update"
	scope := Object{"number": 7}
	p, name, e := f.authorize(w, "issue", scope)
	must(t, e)
	brokenRecord(t, w, name, func() error { _, _, e := f.authorize(w, "issue", scope); return e })
	brokenRecord(t, w, name, func() error { return f.receipt(w, "issue", "") })
	f.request.Confirm = true
	f.request.Plan = p["plan"].(string)
	_, _, e = f.authorize(w, "issue", scope)
	must(t, e)
	link := "https://example.invalid/team/project/issues/"
	wantError(t, f.receipt(w, "issue", link+"9"), "编号")
	wantError(t, f.receipt(rejectRecord(t, w, name, 1), "issue", link+"7"), errInterrupted.Error())
	_, _, e = f.authorize(w, "issue", scope)
	wantError(t, e, "UNKNOWN_RECEIPT")
	must(t, f.receipt(w, "issue", link+"7"))
	if f.urlMatches("https://other.invalid/team/project/issues/7", "issue", 7) || f.urlMatches(link+"7", "issue", -1) {
		t.Fatal("wrong recipient")
	}
}
func TestForgeIssueValidation(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	s.ok("lead", "issue put", Object{"id": "1", "title": "Title", "actual": "observed"})
	x, e := w.issue("1")
	must(t, e)
	mock := &forgeMock{}
	a := platformRequest("github")
	f := forge{mock, "repos/" + a.Project, a}
	for _, tc := range []struct {
		action string
		num    int
		reason string
	}{{"unsupported", 0, "未知工单"}, {"read", 0, "编号"}, {"create", 7, "已有编号"}, {"update", 7, "先用 read"}} {
		bad := f
		bad.request.Action = tc.action
		bad.request.Number = tc.num
		_, e = bad.issue(w, x)
		wantError(t, e, tc.reason)
	}
	other := x
	other.Ticket = &ticket{Platform: "gitlab"}
	_, e = f.issue(w, other)
	wantError(t, e, "其他工单")
	other.Ticket = &ticket{Platform: a.Platform, Project: a.Project, Number: "no"}
	_, e = f.issue(w, other)
	wantError(t, e, "编号")
	draft := f
	draft.request.Title = ""
	draft.request.Body = ""
	_, e = draft.issue(w, x)
	wantError(t, e, "先创建")
	badItem := x
	badItem.ID = "../outside"
	_, e = draft.issue(w, badItem)
	wantError(t, e, "路径")
	draft.request.Body = sampleAssignment + "placeholder-value"
	_, e = draft.issue(w, x)
	wantError(t, e, "脱敏")
	query := f
	query.request.Action = "read"
	query.request.Number = 8
	_, e = query.issue(w, x)
	wantError(t, e, "工单项目")
	query.api = platformFunc(func(string, string, any, any) error { return errInterrupted })
	_, e = query.issue(w, x)
	wantError(t, e, errInterrupted.Error())
	plan, e := f.issue(w, x)
	must(t, e)
	f.request.Confirm = true
	f.request.Plan = plan.(Object)["plan"].(string)
	_, e = f.issue(w, x)
	must(t, e)
	if mock.writes != 1 {
		t.Fatal("duplicate create")
	}
	_, e = f.saveIssue(w, x, apiRecord{Number: 7, HTML: "https://example.invalid/team/project/issues/7", State: "open"})
	wantError(t, e, "STALE_REVISION")
	x, e = w.issue("1")
	must(t, e)
	f.request.Action = "update"
	f.request.Confirm = false
	plan, e = f.issue(w, x)
	must(t, e)
	f.request.Plan = plan.(Object)["plan"].(string)
	f.request.Confirm = true
	_, e = f.issue(w, x)
	must(t, e)
	if mock.writes != 2 {
		t.Fatal("missing update")
	}
}
func TestUnconfirmedIssueWrite(t *testing.T) {
	for _, which := range []string{"no number", "lost response", "still open"} {
		t.Run(which, func(t *testing.T) {
			s := lab(t)
			s.setup(nil)
			w := s.workspace("lead")
			a := platformRequest("github")
			mock := &forgeMock{}
			x := issue{ID: "1", Title: "title", Actual: "actual"}
			if which == "still open" {
				a.Action = "close"
				x.Ticket = &ticket{Platform: "github", Number: "7", Project: a.Project, URL: "https://example.invalid/team/project/issues/7"}
			}
			writes := 0
			api := platformFunc(func(method, path string, in, out any) error {
				if method != "GET" {
					writes++
					if which == "no number" {
						return nil
					}
					out.(*apiRecord).Number = 7
					return nil
				}
				if which == "lost response" {
					return errors.New("no response")
				}
				return mock.call(method, path, in, out)
			})
			f := forge{api, "repos/" + a.Project, a}
			plan, e := f.issue(w, x)
			must(t, e)
			f.request.Plan = plan.(Object)["plan"].(string)
			f.request.Confirm = true
			_, e = f.issue(w, x)
			wantError(t, e, "")
			_, e = f.issue(w, x)
			wantError(t, e, "UNKNOWN_RECEIPT")
			if writes != 1 {
				t.Fatal("blind retry")
			}
			if _, e = os.Stat(s.file(meta + "/issues/1/issue.yaml")); !os.IsNotExist(e) {
				t.Fatal("saved unconfirmed issue")
			}
		})
	}
}
