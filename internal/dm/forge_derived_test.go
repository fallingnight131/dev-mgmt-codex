package dm

import (
	"strings"
	"testing"
)

func TestDerivedReviewTargets(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			s, repo, _ := remoteSandbox(t)
			w := s.workspace("lead")
			first := changeCommit(t, s.tree("1", "web"), "selection", "A")
			s.publish("1")
			s.derive("1", "2", "pushed")
			changeCommit(t, s.tree("2", "web"), "speed", "B")
			child := s.publish("2")
			m := &forgeMock{child: true, lab: kind == "gitlab", head: child, main: gitTest(t, repo, "rev-parse", "main"), parent: first, target: "main"}
			a := forgeArgs{ID: "2", Repo: "web", Host: "example.invalid", Project: "team/project", Platform: kind, Account: "tester", Action: "create", Title: "提速", Body: "仅验证 B", Verification: "已核对"}
			root, e := platformRoot(a)
			must(t, e)
			f := forge{m, root, a}
			run := func(expected string) {
				t.Helper()
				x := s.task("2")
				f.request.Confirm = false
				p, e := f.review(w, x)
				if expected != "" {
					wantError(t, e, expected)
					return
				}
				must(t, e)
				f.request.Plan = p.(Object)["plan"].(string)
				f.request.Confirm = true
				_, e = f.review(w, x)
				must(t, e)
			}
			run("尚未核实合入")
			f.request.ReviewTarget = "elsewhere"
			run("最终交付目标")
			f.request.ReviewTarget = "feat/1"
			run("只能作为草稿")
			f.request.Draft = true
			m.parent = m.main
			run("来源远端版本")
			m.parent = first
			run("")
			r := s.task("2").Repos["web"]
			if r.Delivery.Target != "main" || r.ReviewTarget != "feat/1" || r.ReviewState != "draft" || m.writes != 1 || m.lab && !strings.HasPrefix(m.last["title"].(string), "Draft: ") || !m.lab && m.last["draft"] != true {
				t.Fatal(m.last, r)
			}
			f.request.Action, f.request.Number, f.request.ReviewTarget = "merge", 7, ""
			run("当前评审状态")
			m.draft = false
			run("不能把派生任务合入")
			f.request.Action = "update"
			run("处于草稿")
			m.draft = true
			f.request.Draft = false
			f.request.ReviewTarget = "main"
			run("尚未核实合入")
			gitTest(t, repo, "merge", "--ff-only", "feat/1")
			run("正式目标版本变化")
			m.main = first
			f.request.Draft = true
			run("")
			if s.task("2").Repos["web"].ReviewTarget != "main" || m.writes != 2 {
				t.Fatal("retarget failed")
			}
			if m.lab && m.last["target_branch"] != "main" || !m.lab && m.last["base"] != "main" {
				t.Fatal("wrong payload")
			}
			m.draft = false
			f.request.Action, f.request.ReviewTarget, f.request.Draft = "merge", "", false
			run("")
			if s.task("2").Repos["web"].Merged == "" || m.writes != 3 {
				t.Fatal("delivery failed")
			}
		})
	}
}
