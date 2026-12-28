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
		"完结网络选型调研":                 "task archived",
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
	for _, txt := range []string{"基于昨天的结果看看", "结束运行", "工单 #12 很慢", "提交一下", "继续上次的开发任务", "怎么创建调研任务"} {
		if s := taskPrompt(txt); s != "" {
			t.Fatal(txt, s)
		}
	}
}

func TestTaskChoiceHint(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	hint := func(prompt string) string {
		return w.lifecycle(lifecycleEvent{Event: "UserPromptSubmit", Prompt: prompt, Turn: "turn"})
	}
	for _, phrase := range []string{
		"请创建一个分支", "给我建个任务用于产品选型", "新建开发任务，优化查询",
		"创建调研任务，比较两套索引方案", "基于产品选型创建新任务", "Create a new research task",
	} {
		if got := hint(phrase); !strings.Contains(got, taskChoiceHint) {
			t.Errorf("missing task dialog reminder for %q: %s", phrase, got)
		}
	}
	for _, phrase := range []string{
		"只调研一下产品选型", "不要创建任务", "如何新建开发任务", "用户说「创建一个任务」是什么意思",
		"归到已有任务", "Don't create a new task", "更新一下当前任务", "给任务 1001 再开一套服务", "基于任务 A 怎么创建 B",
	} {
		if got := hint(phrase); strings.Contains(got, taskChoiceHint) {
			t.Errorf("unexpected task dialog reminder for %q: %s", phrase, got)
		}
	}
	if exists(s.file(meta + "/local/task-counter.yaml")) {
		t.Fatal("checking intent allocated a task")
	}
	if !strings.Contains(instructions, taskChoiceHint) {
		t.Fatal("missing creation guidance in the workspace template")
	}
}

func TestResearchReuseHint(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	for _, tc := range []struct {
		prompt string
		create bool
	}{
		{"基于产品选型调研成果创建开发任务", true},
		{"参考两份调研新建分支", true},
		{"Create a new development task based on the research", true},
		{"在当前任务吸收「选型提速」的调研成果", false},
		{"使用选型提速的调研成果", false},
		{"使用「选型提速调研」的成果", false},
		{"吸收「选型提速调研」的成果", false},
		{"找一下已完结的调研任务 1002", false},
		{"已归档调研任务的结论", false},
		{"基于已完结的调研任务 1002 创建开发任务", true},
		{"在当前任务参考调研成果创建索引", false},
		{"参考已归档的调研任务，不要新建任务", false},
		{"基于实验结果创建对比图", false},
		{"查找相关调研", false},
	} {
		hint := w.lifecycle(lifecycleEvent{Event: "UserPromptSubmit", Prompt: tc.prompt, Turn: "turn"})
		if !strings.Contains(hint, researchHint) || strings.Contains(hint, taskChoiceHint) != tc.create {
			t.Errorf("wrong research or creation hint for %q: %s", tc.prompt, hint)
		}
		if strings.Contains(hint, "from_task") || strings.Contains(hint, "task sources") || strings.Contains(hint, "task close") {
			t.Errorf("research reference triggered a branch or closure hint: %s", hint)
		}
	}
}
