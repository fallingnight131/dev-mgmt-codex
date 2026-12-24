package dm

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Never follow transcript_path or persist entire replies or prompts. Only
// the dedicated inbox may extract diagram blocks and relative image paths.
// Pending events contain counters and sanitized image payloads only.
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

const dispatchHint = "本项目使用 dev-mgmt。若用户请求启动、运行、重启、停止、构建或部署项目服务，先使用 dev-mgmt:workspace 的 ops route。主工作会话不得直接运行脚本或启动服务。由运维用 ops resolve 确认分别运行、组合或全部集成，检查数据库、队列和登录占用。无服务、缺运行方式或冲突时先 ops discover，弹框确认并用 ops choose 保存，禁止绕过计划直接跑脚本。核实已绑定的运维管理会话，缺少本次跨会话发送授权时先询问；若已有进程，交接现场并避免重复启动。仅咨询时不执行。"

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
	if w.readConfig() != nil {
		return hint
	}
	if files, err := w.rotationEntries(hookSpool); err == nil && len(files) > 0 {
		if unlock, e := w.lock("workspace"); e == nil {
			err = w.replayHooks(8)
			unlock()
			if err != nil {
				hint += " 尚有未合并的会话事件，请用 status brief 核对，保留待补录文件。"
			}
		}
	}
	hint = strings.TrimSpace(hint + w.pictureHint(a))
	if !w.Config.Rotation.Enabled {
		return hint
	}
	all, e := w.usage()
	if e != nil {
		return hint
	}
	u := all[self.ID]
	if b.involves(self.ID) || w.Config.Rotation.policies()[self.Role].Mode == "manual" || u.Reminder.LastPrompt == digest([]byte(a.Turn)) {
		return hint
	}
	stage, _ := w.Config.Rotation.threshold(self, u)
	feedback := mentionsSessionDifficulty(a.Prompt)
	if feedback {
		hint += " 核实用户本轮是否主动反馈当前会话卡顿、历史过长或反复遗忘。排除引用、否定和业务问题。仅在属实时向 signals 提交 latency、large_history 或 quality，静默后也仅回应本次。"
	}
	if stage > 0 || feedback {
		hint += " 按 dev-mgmt:workspace 在安全节点用 rotation check，传 prompt_turn=" + a.Turn + "。仅当 claimed=true 时按返回阶段弹框询问一次。明确选择才用 rotation decide，漏答不登记，未经授权不轮换。"
	}
	return strings.TrimSpace(hint)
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
	if task && has("结束", "完结", "收尾", "回收", "归档", "finish", "close", "archive") {
		return "若用户要求结束任务，使用 dev-mgmt:workspace 的 task close 查看影响并弹框选择全部结束、只结束本任务或归档保留分支。先提取记忆，回读归档后用 task archived 回收。只咨询时不执行。"
	}
	if (has("基于", "从当前", "派生", "以当前", "为基线", "based on", "derive", "branch from", "from task") || task && has("从", "基線", "基线", "接着")) && has("创建", "新建", "新开", "开个", "开一", "另开", "派生", "再开", "新任务", "新分支", "create", "branch", "new task") {
		return "若用户要基于已有任务新建，用 dev-mgmt:workspace 的 task sources 核实来源。工单提炼为新任务，task plan 传 from_task，弹框选已推送、本地提交、最新远端或指定未提交文件。不得改父任务。只咨询时不创建。"
	}
	if has("同步主干", "同步到主干", "更新主干", "合并主干", "同步父任务", "跟进父任务", "更新远端", "rebase", "变基", "merge main", "sync main", "强推", "强制推送", "force push", "force-push", "--force", "push -f") ||
		has("主分支", "主干", "main", "父分支", "父任务") && has("同步", "拉取", "合进", "并入", "更新到") {
		return "按 dev-mgmt:workspace 用 task dependency、git sync-plan 区分主干与父版本，核对下游影响。已推送或有 MR 也可由单人维护，线性历史可选 rebase，多人协作优先 merge。不明确时弹框。共享变基与强推分别授权，只改指定分支。git push 预检后仅用精确旧提交号 force_with_lease，远端变化立即停止。只咨询时不获取或修改。"
	}
	return ""
}

// The prompt can be quoting another user or describing application latency.
// Ask the agent to verify the meaning. Never store or act on a match.
func mentionsSessionDifficulty(prompt string) bool {
	prompt = strings.ToLower(prompt)
	for _, phrase := range []string{"会话太卡", "会话很卡", "会话卡", "对话太卡", "对话卡顿", "聊天太卡", "聊天卡顿", "会话加载慢", "历史太长", "历史过长", "会话太长", "你又忘", "反复遗忘", "老是忘", "总是忘", "又搞混", "chat is slow", "conversation is lagging", "you keep forgetting"} {
		if strings.Contains(prompt, phrase) {
			return true
		}
	}
	return false
}
