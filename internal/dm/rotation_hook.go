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
// Skipped events leave estimates. Hooks cannot authorize actions.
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
		// Prompt context is read-only. Counters use the same nonblocking lock
		// and cursor as rotation check. Skip rather than interrupting a turn.
		if a.Event != "UserPromptSubmit" {
			var s sessions
			if w.read(sessionsFile, &s) != nil || s.find(a.Session).ID == "" {
				break
			}
			unlock, e := w.lock("workspace")
			if e != nil {
				break
			}
			defer unlock()
		}
		if hint := w.lifecycle(a); hint != "" {
			return Object{"hookSpecificOutput": Object{"hookEventName": "UserPromptSubmit", "additionalContext": hint}}
		}
		break
	}
	return Object{}
}

const dispatchHint = "本项目使用 dev-mgmt。若用户请求启动、运行、重启、停止、构建或部署项目服务，先使用 dev-mgmt:workspace 的 ops route。主工作会话不得直接运行脚本或启动服务。由运维用 ops resolve 确认分别运行、组合或全部集成，检查数据库、队列和登录占用。核实已绑定的运维管理会话，缺少本次跨会话发送授权时先询问；若已有进程，交接现场并避免重复启动。仅咨询时不执行。"

func (w *workspace) lifecycle(a lifecycleEvent) string {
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
		if a.Event == "UserPromptSubmit" {
			return "当前会话处在 dev-mgmt 交接期。先用 rotation show 核实进度，完成接管前不得写入业务文件或操作服务。"
		}
		return ""
	}
	if self.ID == "" {
		if a.Event == "UserPromptSubmit" && b.retired(w.Actor) {
			return "dev-mgmt 已将本会话的职责交接给新会话。先用 rotation show 核查接管者，保持只读，不要恢复运行或写入。"
		}
		return ""
	}
	hint := ""
	if a.Event == "UserPromptSubmit" && self.Role != "operations" {
		prompt := strings.ToLower(a.Prompt)
		for _, signal := range []string{"启动", "重启", "停掉", "停服务", "停止", "关闭服务", "运行项目", "运行服务", "开工", "再开一套", "分别运行", "组合预览", "集成预览", "跑起来", "本地跑一下", "拉起", "部署", "构建服务", "start", "stop", "deploy", "bring up", "run the project"} {
			if strings.Contains(prompt, signal) {
				hint = dispatchHint
				break
			}
		}
	}
	if w.readConfig() != nil {
		return hint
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
	if a.Event == "UserPromptSubmit" {
		advice := w.Config.Rotation.advice(self, u, rotationCheck{}, "")
		if !b.involves(self.ID) && advice["level"] != "none" {
			hint += " 当前会话已到轮换评估节点。按 dev-mgmt:workspace 的 rotation check 在安全节点核对，只有 prompt 为 true 时才建议轮换，未经用户确认不执行。"
		}
		return strings.TrimSpace(hint)
	}
	if w.guardRotation("rotation check") != nil {
		return ""
	}
	switch a.Event {
	case "Stop":
		if u.observe(rotationCheck{After: u.Last, Turns: []turnSample{{ID: a.Turn}}}) != nil || u.Turns == all[self.ID].Turns {
			return ""
		}
	case "PostCompact":
		key := digest([]byte(a.Turn))
		v := u.Seen[key]
		if a.Trigger != "auto" || v.Compactions > 0 {
			return ""
		}
		if u.Seen == nil {
			u.Seen = map[string]observedTurn{}
		}
		v.Compactions = 1
		u.Seen[key] = v
		u.Compactions++
	default:
		return ""
	}
	u.Revision++
	all[self.ID] = u
	// No model continuation, state change to the binding or chat operation.
	// A delayed/failed write can be backfilled with rotation check.
	_ = w.save(usageFile, all)
	return ""
}
