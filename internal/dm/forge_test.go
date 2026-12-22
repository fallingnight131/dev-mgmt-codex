package dm

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type forgeMock struct {
	child     bool
	parent    string
	main      string
	draft     bool
	ignore    bool
	last      Object
	lab       bool
	opened    bool
	failWrite bool
	writes    int
	target    string
	head      string
	merge     bool
	closed    bool
	updated   string
}

func (m *forgeMock) call(method, path string, payload any, dst any) error {
	var value any
	id := 7
	web := "https://example.invalid/team/project"
	switch {
	case path == "user":
		value = Object{"login": "tester", "username": "tester"}
	case strings.Contains(path, "/branches/"):
		h := m.head
		if strings.HasSuffix(path, "/main") {
			h = strings.Repeat("1", 40)
			if m.main != "" {
				h = m.main
			}
		} else if m.child && strings.Contains(path, "feat%2F1") {
			h = m.parent
		}
		value = Object{"commit": Object{"sha": h, "id": h}}
	default:
		if method != "GET" {
			m.writes++
			m.opened = true
			if m.failWrite {
				return errors.New("connection dropped")
			}
			if m.child && !strings.HasSuffix(path, "/merge") {
				p := payload.(Object)
				m.last = p
				if !m.ignore {
					if m.lab {
						m.draft = strings.HasPrefix(p["title"].(string), "Draft: ")
					} else if method == "POST" {
						m.draft = p["draft"] == true
					}
					if target, ok := p["target_branch"].(string); ok {
						m.target = target
					}
					if target, ok := p["base"].(string); ok {
						m.target = target
					}
				}
			}
			if strings.HasSuffix(path, "/merge") {
				if payload.(Object)["sha"] != m.head {
					return errors.New("missing sha")
				}
				m.merge = true
			}
			if p, ok := payload.(Object); ok && (p["state"] == "closed" || p["state_event"] == "close") {
				m.closed = true
			}
		}
		item := apiRecord{State: "open", Updated: m.updated}
		if m.closed {
			item.State = "closed"
		}
		if m.lab {
			item.IID = id
			item.Web = web + "/-/issues/7"
			if !m.closed {
				item.State = "opened"
			}
		} else {
			item.Number = id
			item.HTML = web + "/issues/7"
		}
		if !strings.Contains(path, "/issues") {
			if m.lab {
				item.Web = web + "/-/merge_requests/7"
				item.Source = "feat/1"
				item.Target = m.target
				item.SHA = m.head
				item.SourceID = 3
				item.TargetID = 3
			} else {
				item.HTML = web + "/pull/7"
				item.Head.Ref = "feat/1"
				item.Base.Ref = m.target
				item.Head.SHA = m.head
				item.Base.SHA = strings.Repeat("1", 40)
				item.Base.Repo.FullName = "team/project"
				item.Head.Repo.FullName = item.Base.Repo.FullName
			}
			if m.child {
				item.Draft = m.draft
				item.Source, item.Head.Ref = "perf/2", "perf/2"
				item.Base.SHA = m.main
				if m.target != "main" {
					item.Base.SHA = m.parent
				}
			}
			if m.merge {
				item.State = "merged"
				item.Merged = true
				item.MergeSHA = strings.Repeat("2", 40)
			}
		}
		if strings.Contains(path, "?") {
			value = []apiRecord{}
			if m.opened {
				value = []apiRecord{item}
			}
		} else {
			value = item
		}
	}
	b, e := json.Marshal(value)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, dst)
}
func TestForge(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			s := lab(t)
			setupRepos(s, "web")
			s.create("1", "web")
			w, e := openWorkspace(s.dir, "lead")
			must(t, e)
			task, e := w.task("1")
			must(t, e)
			r := task.Repos["web"]
			r.Pushed = gitTest(t, s.tree("1", "web"), "rev-parse", "HEAD")
			must(t, task.save(w))
			mock := &forgeMock{head: r.Pushed, target: "main", lab: kind == "gitlab"}
			a := forgeArgs{ID: "1", Repo: "web", Host: "example.invalid", Project: "team/project", Platform: kind, Account: "tester", Action: "create", Title: "标题", Body: "内容", Verification: "已核实"}
			root, e := platformRoot(a)
			must(t, e)
			if !remoteMatches("git@example.invalid:team/project.git", a) || remoteMatches("https://wrong.invalid/team/project", a) {
				t.Fatal("host check")
			}
			f := forge{mock, root, a}
			must(t, f.account())
			planned, e := f.review(w, task)
			must(t, e)
			if mock.writes != 0 {
				t.Fatal("plan wrote")
			}
			f.request.Plan = planned.(Object)["plan"].(string)
			f.request.Confirm = true
			_, e = f.review(w, task)
			must(t, e)
			task, e = w.task("1")
			must(t, e)
			_, e = f.review(w, task)
			must(t, e)
			if mock.writes != 1 {
				t.Fatal("duplicated request")
			}
			mock.target = "other"
			if _, e = f.review(w, task); e == nil {
				t.Fatal("wrong target accepted")
			}
			mock.target = "main"
			f.request.Action = "merge"
			f.request.Number = 7
			f.request.Confirm = false
			task, e = w.task("1")
			must(t, e)
			planned, e = f.review(w, task)
			must(t, e)
			f.request.Plan = planned.(Object)["plan"].(string)
			f.request.Confirm = true
			mock.updated = "changed"
			if _, e = f.review(w, task); e == nil || mock.writes != 1 {
				t.Fatal("stale plan used")
			}
			mock.updated = ""
			_, e = f.review(w, task)
			must(t, e)
			task, e = w.task("1")
			must(t, e)
			if task.Repos["web"].Merged == "" || mock.writes != 2 {
				t.Fatal("no merged receipt")
			}

			s.ok("lead", "issue put", Object{"id": "bug", "title": "测试", "actual": "现象"})
			s.ok("lead", "issue draft", Object{"id": "bug"})
			f.request = a
			f.request.ID = "bug"
			f.request.Body = ""
			i, e := w.issue("bug")
			must(t, e)
			planned, e = f.issue(w, i)
			must(t, e)
			f.request.Plan = planned.(Object)["plan"].(string)
			f.request.Confirm = true
			mock.failWrite = true
			if _, e = f.issue(w, i); e == nil {
				t.Fatal("expected receipt loss")
			}
			mock.failWrite = false
			if _, e = f.issue(w, i); e == nil || mock.writes != 3 {
				t.Fatal("ambiguous publish retried")
			}
			f.request.Action = "read"
			f.request.Number = 7
			f.request.Confirm = false
			_, e = f.issue(w, i)
			must(t, e)
			i, e = w.issue("bug")
			must(t, e)
			if i.Ticket == nil || i.Ticket.Number != "7" {
				t.Fatal("ticket not recovered")
			}
			f.request.Action = "close"
			planned, e = f.issue(w, i)
			must(t, e)
			f.request.Plan = planned.(Object)["plan"].(string)
			f.request.Confirm = true
			_, e = f.issue(w, i)
			must(t, e)
			i, e = w.issue("bug")
			must(t, e)
			if i.Ticket.Status != "closed" || i.Status != "open" {
				t.Fatal("ticket state coupled with local issue")
			}
		})
	}
}
