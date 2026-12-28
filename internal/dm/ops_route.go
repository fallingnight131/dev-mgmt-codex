package dm

import (
	"errors"
	"fmt"
	"strings"
)

// Routing is a proposal. It cannot send a desktop message or serve as a
// delivery receipt. The operator is the default, delegation is request-scoped.
type opsRouteArgs struct {
	RequestID string   `json:"request_id,omitempty"`
	Request   string   `json:"request"`
	Task      string   `json:"task"`
	Existing  string   `json:"existing"`
	Tasks     []string `json:"tasks,omitempty"`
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
	result["delegate_once_available"] = result["state"] != "handover" && w.require("primary", "operations", "development") == nil
	result["instructions"] = "默认交运维。确认实例、运行方式和占用，复用已有服务。仅查看用 ops entry，明确的本地代办用 delegate_once。"
	if a.RequestID != "" {
		if valid(a.RequestID) != nil {
			return nil, errors.New("请求编号无效")
		}
		d, err := w.requestPlan(a.RequestID)
		if err != nil {
			return nil, err
		}
		if d != nil {
			result["existing_request"] = Object{"id": d.ID, "planner": d.Planner, "state": d.State, "results": d.Results}
			result["state"] = "existing"
			result["may_execute"], result["requires_send_permission"] = false, false
			result["instructions"] = "已有请求，先回读结果及现场，勿重复派发"
		}
	}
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

func (w *workspace) checkTransfer() error {
	var j journal
	if err := optional(w.read(journalFile, &j)); err != nil {
		return err
	}
	if j.Transfer.pending() && j.Transfer.State != "verify" && j.Transfer.State != "verifying" {
		return errors.New("INIT_RUNTIME_PENDING 运行目录迁移中断，先用 init runtime 核对现场和回退")
	}
	return nil
}
func (w *workspace) runtimeOwner() error {
	if e := w.checkTransfer(); e != nil {
		return e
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
