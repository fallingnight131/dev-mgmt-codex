package dm

import (
	"errors"
	"fmt"
	"strings"
)

// Routing is a proposal. It cannot send a desktop message or serve as a
// delivery receipt. Even "start locally" belongs to the bound operator.
type opsRouteArgs struct {
	Request  string   `json:"request"`
	Task     string   `json:"task"`
	Existing string   `json:"existing"`
	Tasks    []string `json:"tasks,omitempty"`
}

func (b rotationBook) opsRoute(s sessions, actor string) Object {
	target := s.Operations.ID
	state := "dispatch"
	switch {
	case target == "":
		state = "unbound"
	case b.frozen(target) || b.frozen(actor):
		state = "handover"
	case actor == target:
		state = "execute"
	}
	return Object{"state": state, "target": target, "requires_send_permission": state == "dispatch", "may_execute": state == "execute"}
}

func routeOperations(w *workspace, a opsRouteArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if strings.TrimSpace(a.Request) == "" || safeObject(a) != nil {
		return nil, errors.New("请提供已脱敏的运维请求和已有运行情况")
	}
	if a.Task != "" {
		a.Tasks = append(a.Tasks, a.Task)
	}
	for _, id := range a.Tasks {
		if _, e := w.task(id); e != nil {
			return nil, e
		}
	}
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return nil, e
	}
	b, e := w.rotations()
	if e != nil {
		return nil, e
	}
	result := b.opsRoute(s, w.Actor)
	result["request"] = a.Request
	result["task"] = a.Task
	result["tasks"] = a.Tasks
	result["origin_task"] = s.find(w.Actor).Task
	result["existing"] = a.Existing
	result["direct_launch_allowed"] = false
	result["next_command"] = "ops resolve"
	result["instructions"] = "路由只核对职责，不是启动授权。由运维用 ops resolve 区分分别运行、组合和全部集成。方案为空、待选择或与现场不符时先 ops discover，弹框逐服务确认 Docker、Compose 或本机运行，ops choose 持久化。不得绕过计划调用历史脚本。核对运行方案、现有进程、端口、容器、数据库、队列和登录入口。歧义或干扰先弹框确认，复用现场，只补必要操作，回报就绪检查和访问地址。"
	return result, nil
}

// Only a watcher which already holds preview-watch can follow a verified
// handoff. An interactive command always checks the caller's current role.
// Call under the workspace lock, before refreshing or running a profile.
func (w *workspace) runningWatchOwner() error {
	if err := w.guardRotation("preview watch"); err != nil {
		return err
	}
	if err := w.runtimeOwner(); err == nil {
		return nil
	}
	b, err := w.rotations()
	if err != nil {
		return err
	}
	candidate := *w
	for range len(b) {
		prior := candidate.Actor
		for _, r := range b {
			if r.Source.ID == prior && (r.Source.Role == "operations" || r.Source.Role == "primary") && r.transferred() {
				candidate.Actor = r.Next
				break
			}
		}
		if prior == candidate.Actor {
			break
		}
		if err = candidate.guardRotation("preview watch"); err != nil {
			return err
		}
		if candidate.runtimeOwner() == nil {
			w.Actor = candidate.Actor
			return nil
		}
	}
	return w.runtimeOwner()
}

func (w *workspace) runtimeOwner() error {
	var j journal
	if err := optional(w.read(journalFile, &j)); err != nil {
		return err
	}
	if j.Transfer.pending() && j.Transfer.State != "verify" && j.Transfer.State != "verifying" {
		return errors.New("INIT_RUNTIME_PENDING 运行目录迁移中断，先用 init runtime 核对现场和回退")
	}
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return e
	}
	if w.Actor != "" && w.Actor == s.Operations.ID {
		return nil
	}
	if w.Actor == "" || s.find(w.Actor).ID == "" {
		return errors.New("OPERATIONS_REQUIRED 未绑定当前会话或职责不匹配，请先核对运维绑定")
	}
	if s.Operations.ID != "" {
		return fmt.Errorf("OPERATIONS_REQUIRED 运行操作由已绑定的运维会话 %s 执行，先用 ops route 核对交接目标", s.Operations.ID)
	}
	// Existing projects may explicitly opt out of an operations session.
	return w.require("primary")
}
