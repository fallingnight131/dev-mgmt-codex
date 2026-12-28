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

const taskChoiceHint = "仅在用户要求新建任务时，用同一弹框确认类型和任务名。类型只列开发任务、调研任务，按意图排序。沿用用户给的名称或建议一个，可直接改名。两项确认后，调研不建开发分支，开发先查高度相关的调研，单独确认代码基线。"

const researchHint = "用 research find 按主题或关键词查找，含已完结任务。按 id 核对当时的快照和适用条件，区分旧交接和现稿。调研资料不决定 Git 起点。已有任务就地吸收，未要求新建时不另开任务。"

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
	// Only remind the agent about the dialog. The agent ranks the options
	// from the user's goal; a keyword never selects a task type.
	derived := has("基于", "从当前", "派生", "以当前", "为基线", "based on", "derive", "branch from", "from task") || task && has("从", "基線", "基线", "接着")
	question := has("怎么创建", "如何创建", "怎么新建", "如何新建", "how to create", "how do i create")
	newTask := task && !question && (mentionsNewTask(s) || derived && has("新任务", "新分支", "branch from"))
	// A quoted topic has already been removed. Keep the surrounding
	// request (e.g. “吸收「某某调研」的成果”) without parsing quoted instructions.
	research := has("调研", "研究成果", "实验结果", "实验结论", "research", "experiment results", " 的成果", " 的结论")
	if research && has("吸收", "使用", "参考", "基于", "复用", "按照", "采用", "借鉴", "查找", "查一下", "找一下", "搜索", "检索", "based on", "use ", "apply ", "find ", "reuse ") {
		if newTask {
			return taskChoiceHint + researchHint
		}
		return researchHint
	}
	if research && has("结束", "完结", "收尾", "归档", "finish", "close", "archive") {
		if has("已完结", "已结束", "已归档", "已经完结", "已经结束", "已经归档", "closed", "archived") {
			return researchHint
		}
		return "仅用户要求完结时用 task close，先整理结论、条件、未决项和文件引用，核验完结快照。只归档获授权的独占调研会话，凭真实回执 task archived。咨询不执行。"
	}
	if task && has("结束", "完结", "收尾", "回收", "归档", "finish", "close", "archive") {
		return "结束任务先 task close 核对影响和用户选择，提取记忆，核实归档后 task archived 再回收。咨询不执行。"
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
