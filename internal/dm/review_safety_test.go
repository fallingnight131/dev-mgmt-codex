package dm

import (
	"strings"
	"testing"
)

func reviewFixture(t *testing.T, kind string) (forge, *forgeMock, task) {
	t.Helper()
	a := platformRequest(kind)
	m := &forgeMock{lab: kind == "gitlab", head: strings.Repeat("a", 40), target: "main"}
	root, e := platformRoot(a)
	must(t, e)
	item := task{ID: "1", Rev: 2, Repos: map[string]*taskRepo{"web": {Pushed: m.head, Delivery: delivery{Source: "feat/1", Target: "main"}}}}
	return forge{m, root, a}, m, item
}
func TestReviewMapping(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		f, m, item := reviewFixture(t, kind)
		tr := item.Repos["web"]
		var record apiRecord
		must(t, m.call("GET", "pulls/7", nil, &record))
		record.Draft = true
		got, e := f.normalize(record, tr)
		must(t, e)
		if got.State != "draft" {
			t.Fatal("draft treated as open")
		}
		record.Draft = false
		if kind == "gitlab" {
			record.State = "merged"
			v, e := f.normalize(record, tr)
			must(t, e)
			if v.Merged != tr.Pushed {
				t.Fatal("missing fast-forward merge commit")
			}
			record.TargetID++
		} else {
			record.Base.Repo.FullName = "someone/other"
		}
		_, e = f.normalize(record, tr)
		wantError(t, e, "")
		_, e = f.normalize(apiRecord{}, tr)
		wantError(t, e, "不匹配")
		_, _, e = f.reviewRead("reviews", 8, tr)
		wantError(t, e, "编号")
		m.opened = true
		id, e := f.findOpen("reviews", tr)
		must(t, e)
		if id != 7 {
			t.Fatal("failed to reuse existing request")
		}
		m.target = "other"
		_, e = f.findOpen("reviews", tr)
		wantError(t, e, "目标")
		f.api = platformFunc(func(method, path string, in, dst any) error {
			if list, ok := dst.(*[]apiRecord); ok {
				*list = []apiRecord{{}, {}}
				return nil
			}
			return errInterrupted
		})
		_, e = f.findOpen("reviews", tr)
		wantError(t, e, "多个请求")
		_, _, e = f.reviewRead("reviews", 7, tr)
		wantError(t, e, errInterrupted.Error())
	}
}

func TestWrongReviewDetails(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	f, m, item := reviewFixture(t, "github")
	for _, edit := range []func(*forgeArgs){
		func(a *forgeArgs) { a.Action = "delete" }, func(a *forgeArgs) { a.Action = "read" },
		func(a *forgeArgs) { a.Verification = "" }, func(a *forgeArgs) { a.Body = "" },
	} {
		bad := f
		edit(&bad.request)
		_, e := bad.review(w, item)
		wantError(t, e, "")
	}
	tr := item.Repos["web"]
	tr.Review = "https://example.invalid/other"
	_, e := f.review(w, item)
	wantError(t, e, "登记链接")
	tr.Review = ""
	for _, suffix := range []string{"?", "branches/main", "branches/feat%2F1"} {
		bad := f
		bad.api = platformFunc(func(method, path string, in, out any) error {
			if strings.Contains(path, suffix) {
				return errInterrupted
			}
			return m.call(method, path, in, out)
		})
		_, e = bad.review(w, item)
		wantError(t, e, errInterrupted.Error())
	}
	m.head = strings.Repeat("b", 40)
	_, e = f.review(w, item)
	wantError(t, e, "源提交")
	m.head = tr.Pushed
	noBase := f
	noBase.api = platformFunc(func(method, path string, in, out any) error {
		if strings.HasSuffix(path, "branches/main") {
			return nil
		}
		return m.call(method, path, in, out)
	})
	_, e = noBase.review(w, item)
	wantError(t, e, "目标版本")
	m.closed = true
	f.request.Number = 7
	_, e = f.review(w, item)
	wantError(t, e, "已关闭")
	f.request.Action = "merge"
	_, e = f.review(w, item)
	wantError(t, e, "评审状态")
	m.closed = false
	m.opened = true
	f.request.Number = 0
	_, e = f.review(w, item)
	wantError(t, e, "指定评审编号")
	_, e = f.saveReview(w, reviewArgs{ID: "missing"})
	wantError(t, e, "")
	if m.writes != 0 {
		t.Fatal("wrote through failed preflight")
	}
}
func TestAmbiguousReviewWrites(t *testing.T) {
	for _, action := range []string{"lost", "no number", "read failed", "unverified merge", "github update", "gitlab update"} {
		t.Run(action, func(t *testing.T) {
			s := lab(t)
			s.setup(nil)
			w := s.workspace("lead")
			kind := "github"
			if action == "gitlab update" {
				kind = "gitlab"
			}
			f, m, item := reviewFixture(t, kind)
			switch action {
			case "unverified merge":
				f.request.Action = "merge"
				f.request.Number = 7
			case "github update", "gitlab update":
				f.request.Action = "update"
				f.request.Number = 7
			}
			writes := 0
			lostRead := false
			f.api = platformFunc(func(method, path string, body, dst any) error {
				if method != "GET" {
					writes++
					if action == "lost" {
						return errInterrupted
					}
					if action == "no number" {
						return nil
					}
					if action == "github update" && method != "PATCH" || action == "gitlab update" && method != "PUT" {
						t.Fatal("wrong update method")
					}
					dst.(*apiRecord).Number = 7
					return nil
				}
				if writes > 0 && !lostRead && (action == "read failed" || action == "github update" || action == "gitlab update") {
					lostRead = true
					return errInterrupted
				}
				return m.call(method, path, body, dst)
			})
			plan, e := f.review(w, item)
			must(t, e)
			f.request.Confirm = true
			f.request.Plan = plan.(Object)["plan"].(string)
			_, e = f.review(w, item)
			wantError(t, e, "")
			_, e = f.review(w, item)
			wantError(t, e, "UNKNOWN_RECEIPT")
			if writes != 1 {
				t.Fatal("resent unverified review write")
			}
		})
	}
}
