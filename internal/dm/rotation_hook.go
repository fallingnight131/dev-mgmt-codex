package dm

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Never follow transcript_path or persist entire replies or prompts. Only
// the dedicated inbox may extract diagram blocks and relative image paths.
// Only sanitized picture payloads are queued.
type lifecycleEvent struct {
	Reply        string `json:"last_assistant_message"`
	Session      string `json:"session_id"`
	Turn         string `json:"turn_id"`
	Event        string `json:"hook_event_name"`
	Agent        string `json:"agent_id"`
	Cwd          string `json:"cwd"`
	Prompt       string `json:"prompt"`
	Trigger      string `json:"trigger"`
	Continuation bool   `json:"stop_hook_active"`
}

func hookOutput(in io.Reader) Object {
	var a lifecycleEvent
	if json.NewDecoder(io.LimitReader(in, 4<<20)).Decode(&a) != nil || a.Agent != "" || a.Continuation || valid(a.Session, a.Turn) != nil {
		return Object{}
	}
	cwd, e := os.Getwd()
	if e != nil || !filepath.IsAbs(a.Cwd) || !samePath(cwd, a.Cwd) {
		return Object{}
	}
	for dir := cwd; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if !exists(filepath.Join(dir, meta, "workspace.yaml")) {
			continue
		}
		w, e := openWorkspace(dir, a.Session)
		if e != nil || !w.initialized() {
			break
		}
		if a.Event != "UserPromptSubmit" {
			w.submitHook(a)
			break
		}
		if hint := w.lifecycle(a); hint != "" {
			return Object{"hookSpecificOutput": Object{"hookEventName": "UserPromptSubmit", "additionalContext": hint}}
		}
		break
	}
	return Object{}
}

var promptReferences = regexp.MustCompile("(?s)```.*?```|`[^`]+`|“[^”]*”|「[^」]*」|\"[^\"]*\"|(?i:(不要|禁止|别|暂不|无需|不用)(再|去|帮我)?(启动|重启|停止|部署|提交|推送|变基|创建|新建|新开|另开)|(?:do not|don't|never) (?:start|stop|restart|deploy|commit|create(?: a new)?))")

const dispatchHint = "dev-mgmt：实际启停默认由运维负责，ops route 核对归属和在途请求。仅查看热更新无需派单。明确的本地代办按授权范围执行。咨询不执行。"

const taskChoiceHint = "仅在用户要求新建任务时，弹框只确认任务名，沿用给定名称或建议一个，允许改名。可先建零仓库任务。只读、运行依赖不建分支。确定需要改哪个仓库再确认基线，已有任务用 task add。"

const researchHint = "用 task results 查所有任务的成果，含已完结任务。按 id 和需要的版本核对原件、适用条件和现状，注明采纳的来源。复用成果不改变 Git 起点，未要求新建时沿用当前任务。"

const checkoutHint = "先用 task context 核对本任务。复用已有工作树，已释放用 task resume。确需修改新仓库时，用 task add 预检，弹框确认范围、原因、英文分支和基线后追加。"

// Match only short explicit handoff requests. Never infer one from latency,
// conversation length, quoted examples or a question about rotation.
var manualHandoff = regexp.MustCompile(`^(?:现在)?(?:请|麻烦)?(?:帮我)?(?:把|将)?(?:(?:当前|这个|主工作|主|运维管理|运维|开发|调研)?会话轮换(?:一下)?|轮换(?:一下)?(?:当前|这个|主工作|主|运维管理|运维|开发|调研)?会话|换个新会话继续)[。！!]*$`)

func (w *workspace) lifecycle(a lifecycleEvent) string {
	if a.Event != "UserPromptSubmit" {
		return ""
	}
	var s sessions
	if w.read(sessionsFile, &s) != nil {
		return ""
	}
	self := s.find(w.Actor)
	b, e := w.rotations()
	if e != nil {
		return ""
	}
	if b.frozen(w.Actor) {
		return "当前会话处在 dev-mgmt 交接期。先用 rotation show 核实进度，完成接管前不得写入业务文件或操作服务。"
	}
	if self.ID == "" {
		if b.retired(w.Actor) {
			return "dev-mgmt 已将本会话的职责交接给新会话。先用 rotation show 核查接管者，保持只读，不要恢复运行或写入。"
		}
		return ""
	}
	a.Prompt = promptReferences.ReplaceAllString(a.Prompt, " ")
	hint := ""
	if self.Role != "operations" {
		prompt := strings.ToLower(a.Prompt)
		for _, signal := range []string{"启动", "重启", "停掉", "停服务", "停止", "关闭服务", "运行项目", "运行服务", "开工", "再开一套", "分别运行", "组合预览", "集成预览", "跑起来", "本地跑一下", "拉起", "部署", "构建服务", "start", "stop", "deploy", "bring up", "run the project"} {
			if strings.Contains(prompt, signal) {
				hint = dispatchHint
				break
			}
		}
	}
	if hintTask := taskPrompt(a.Prompt); hintTask != "" {
		hint = strings.TrimSpace(hint + " " + hintTask)
	} else if self.ownsTask(self.Task) && (strings.Contains(a.Prompt, "开始实现") || strings.Contains(a.Prompt, "开始开发") || strings.Contains(a.Prompt, "按方案实现")) {
		hint = strings.TrimSpace(hint + " " + checkoutHint)
	}
	if mentionsCommitRequest(a.Prompt) {
		hint = strings.TrimSpace(hint + " " + commitHint)
	}
	if manualHandoff.MatchString(strings.TrimSpace(a.Prompt)) {
		hint = "用户要求手动交接。只处理指定会话，按 rotation show 核对进度和原件，新会话接管后再按授权归档。"
	}
	if files, err := w.rotationEntries(hookSpool); err == nil && len(files) > 0 && w.readConfig() == nil {
		if unlock, e := w.lock("workspace"); e == nil {
			err = w.replayHooks(8)
			unlock()
			if err != nil {
				hint += " 尚有未合并的会话事件，请用 status brief 核对，保留待补录文件。"
			}
		}
	}
	return strings.TrimSpace(hint + w.pictureHint(a))
}

// Routing is deliberately local. A prompt or an attachment never supplies
// authority to run the action, archive a session or create a branch.
func taskPrompt(prompt string) string {
	s := strings.ToLower(prompt)
	has := func(terms ...string) bool {
		for _, v := range terms {
			if strings.Contains(s, v) {
				return true
			}
		}
		return false
	}
	task := has("任务", "分支", "task", "branch", "issue", "work item", "workitem")
	// A change to the repository set belongs to the same task.
	if has("当前任务", "这个任务", "本任务", "existing task", "current task") &&
		has("加上", "增补", "再加", "增加一个仓库", "创建分支", "创建一个分支", "补建分支", "新增分支", "add a repository") && !has("派生", "新任务", "另开", "新建任务") {
		return checkoutHint
	}
	if has("仓库", "工作树", "worktree", "repository", " repo") {
		switch {
		case has("释放", "收起", "暂存工作树", "release worktree", "park "):
			return "用 task park 预检单个工作树，先核实干净、空闲和解除挂接，确认后只释放目录，保留任务、会话和分支。"
		case has("移除", "取消关联", "解绑仓库", "remove repo"):
			return "用 task remove 预检单仓移除，默认保留分支。临时释放用 task park。删除本地分支须另获明确授权，不删远端。"
		case has("追加", "加进", "纳入", "也加", "恢复工作树", "加到当前任务", "加到任务", "增加仓库", "add repo", "resume worktree") || has("当前任务", "本任务") && has("新增", "创建分支", "创建工作树", "恢复"):
			return checkoutHint
		}
	}
	if has("保存", "留存", "登记", "记录", "固化", "save ") && has("阶段成果", "任务成果", "这次成果", "实验结果", "milestone", "task result") {
		return "需要版本时用 task result 保存结论、适用条件、引用及选定的脱敏文件。无需结束任务，日常进度用 task progress。"
	}
	derived := has("基于", "从当前", "派生", "以当前", "为基线", "based on", "derive", "branch from", "from task") || task && has("从", "基線", "基线", "接着")
	question := has("怎么创建", "如何创建", "怎么新建", "如何新建", "how to create", "how do i create")
	newTask := task && !question && (mentionsNewTask(s) || derived && has("新任务", "新分支", "branch from"))
	// A quoted topic has already been removed. Keep the surrounding
	// request (e.g. “吸收「某某调研」的成果”) without parsing quoted instructions.
	research := has("调研", "成果", "实验结果", "实验结论", "research", "experiment results", "task results", "结论", "已归档任务", "已完结任务") || has("吸收", "复用", "借鉴", "参考", "查找", "找一下", "检索") && (task || has("方案", "实现", "经验", "实验", "之前的"))
	if research && has("吸收", "使用", "参考", "基于", "复用", "按照", "采用", "借鉴", "查找", "查一下", "找一下", "搜索", "检索", "based on", "use ", "apply ", "find ", "reuse ") {
		if newTask {
			return taskChoiceHint + researchHint
		}
		return researchHint
	}
	if (research || task) && has("已完结", "已结束", "已归档", "已经完结", "已经结束", "已经归档", "closed", "archived") {
		return researchHint
	}
	if (task || has("调研", "research")) && has("结束", "完结", "收尾", "回收", "归档", "finish", "close", "archive") {
		return "结束任务先 task close 核对范围，提取记忆，整理结论、限制和选定文件，核验快照。只归档获授权的独占任务会话，凭真实回执 task archived 再回收。咨询不执行。"
	}
	if newTask && derived {
		return taskChoiceHint + "仅派生开发代码时用 task sources 核对来源，task plan 指定 from_task，不改父任务。"
	}
	if has("同步主干", "同步到主干", "更新主干", "合并主干", "同步父任务", "跟进父任务", "更新远端", "rebase", "变基", "merge main", "sync main", "强推", "强制推送", "force push", "force-push", "--force", "push -f") ||
		has("主分支", "主干", "main", "父分支", "父任务") && has("同步", "拉取", "合进", "并入", "更新到") {
		return "只咨询不执行。git sync-plan 区分本地 local_base 与远端，task dependency 核对派生范围。多人协作优先 merge，按用户选择。共享变基与强推分别授权，force_with_lease 锁定旧值。"
	}
	if newTask {
		return taskChoiceHint
	}
	return ""
}

// Match the requested object after the verb. “在当前任务创建索引” and
// “给任务再开一个服务” refer to an existing task.
func mentionsNewTask(s string) bool {
	for _, verb := range []string{"创建", "新建", "另建", "建个", "建一", "派生", "新开", "另开", "开个", "开一", "再开", "create ", "new ", "derive "} {
		if _, rest, ok := strings.Cut(s, verb); ok {
			if strings.Contains(rest, "任务") || strings.Contains(rest, "分支") || strings.Contains(rest, "task") || strings.Contains(rest, "branch") {
				return true
			}
		}
	}
	return false
}
