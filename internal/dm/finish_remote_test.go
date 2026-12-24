package dm

import (
	"strings"
	"testing"
)

func TestRetireRemoteUsesExactLeaseAndRetainsParent(t *testing.T) {
	s, repo, remote := remoteSandbox(t)
	head := changeCommit(t, s.tree("1", "web"), "a", "stable")
	s.publish("1")
	s.receiptFor("1", head, "main", "open", "")
	s.derive("1", "2", "")
	in := Object{"id": "1", "repo": "web", "account": "mock", "evidence": "核实账号、评审、专用分支和保留引用"}
	s.fail("dev-1", "task prune-remote", in)
	s.fail("lead", "task prune-remote", Object{"id": "1"})
	s.refused("lead", "task prune-remote", in, "已结束")
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("1", "single", true)))
	s.refused("lead", "task prune-remote", in, "未关闭")
	s.receiptFor("1", head, "main", "closed", "")
	s.refused("lead", "task prune-remote", in, "仍使用")
	s.ok("lead", "task archived", s.archiveInput(s.finishInput("2", "single", false)))
	plan := s.ok("lead", "task prune-remote", in)
	in["confirm"] = true
	s.refused("lead", "task prune-remote", in, "PLAN_CHANGED")
	in["plan"] = plan["plan"]
	gitTest(t, remote, "update-ref", "refs/heads/feat/1", gitTest(t, remote, "rev-parse", "main"))
	s.refused("lead", "task prune-remote", in, "远端分支已变化")
	gitTest(t, remote, "update-ref", "refs/heads/feat/1", head)
	if got := s.ok("lead", "task prune-remote", in); got["state"] != "removed" {
		t.Fatal(got)
	}
	if gitTest(t, remote, "for-each-ref", "refs/heads/feat/1") != "" || gitTest(t, remote, "rev-parse", "main") != gitTest(t, repo, "rev-parse", "main") || gitTest(t, repo, "rev-parse", "refs/dev-mgmt/finished/1/"+head) != head {
		t.Fatal("unexpected refs")
	}
	if s.ok("lead", "task prune-remote", in)["state"] != "absent" {
		t.Fatal("retry must not delete again")
	}
}

func TestTaskNaturalLanguageHint(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("lead")
	for phrase, want := range map[string]string{
		"基于产品选型创建任务选型提速":           "from_task",
		"基于产品选型创建新任务":              "task sources",
		"这个 workitem 基于当前任务另开一个分支": "task sources",
		"结束产品选型任务":                 "task close",
		"让选型提速同步到最新主干":             "git sync-plan",
		"帮 B 变基到 main，父任务还没合":      "task dependency",
		"把主干合进当前分支":                "多人协作优先 merge",
		"我一个人用这个分支，已开 MR，变基后强推":    "共享变基与强推分别授权",
		"安全强推一下":                   "force_with_lease",
		"can I force-push?":        "只咨询",
		"这样可以 rebase 吗":            "只咨询",
		"将1002任务完结":                "task archived",
		"只归档选型任务，保留分支":             "记忆",
	} {
		hint := w.lifecycle(lifecycleEvent{Event: "UserPromptSubmit", Prompt: phrase, Turn: "turn"})
		if !strings.Contains(hint, want) {
			t.Fatalf("%s: %s", phrase, hint)
		}
	}
	for _, txt := range []string{"基于昨天的结果看看", "结束运行", "工单 #12 很慢", "提交一下", "请创建一个分支"} {
		if s := taskPrompt(txt); s != "" {
			t.Fatal(txt, s)
		}
	}
}
