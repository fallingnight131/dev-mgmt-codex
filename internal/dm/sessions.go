package dm

import (
	"errors"
	"slices"
)

const sessionsFile = "local/sessions.yaml"

type session struct {
	ID           string   `json:"id"`
	Role         string   `json:"role"`
	Task         string   `json:"task,omitempty" yaml:"task,omitempty"`
	Title        string   `json:"title,omitempty" yaml:"title,omitempty"`
	Repositories []string `json:"repositories,omitempty" yaml:"repositories,omitempty"`
}
type sessions struct {
	Primary    session   `json:"primary_session" yaml:"primary_session"`
	Operations session   `json:"operations_session" yaml:"operations_session"`
	Others     []session `json:"sessions" yaml:"sessions"`
}

func (s sessions) find(id string) session {
	if s.Primary.ID == id {
		return s.Primary
	}
	if s.Operations.ID == id {
		return s.Operations
	}
	for _, item := range s.Others {
		if item.ID == id {
			return item
		}
	}
	return session{}
}
func (w *workspace) require(roles ...string) error {
	if w.Actor == "" {
		return errors.New("需要 --session 或 CODEX_THREAD_ID")
	}
	var s sessions
	if err := w.read(sessionsFile, &s); err != nil {
		return err
	}
	if !slices.Contains(roles, s.find(w.Actor).Role) {
		return errors.New("未绑定当前会话或职责不匹配")
	}
	return nil
}

type bindArgs struct {
	Session session `json:"session"`
	Replace string  `json:"replace"`
	Confirm bool    `json:"confirm"`
}

func bindSession(w *workspace, a bindArgs) (any, error) {
	if err := w.require("primary"); err != nil {
		return nil, err
	}
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	var s sessions
	if err := w.read(sessionsFile, &s); err != nil {
		return nil, err
	}
	x := a.Session
	// The neutral public role shares the established on-disk writer role.
	// Both old workflows and session rotation can keep their original IDs.
	if x.Role == "task" {
		x.Role = "development"
	}
	if err := valid(x.ID); err != nil {
		return nil, err
	}
	prev := s.find(x.ID)
	if prev.ID != "" && (x.Role != prev.Role || x.Task != prev.Task) {
		return nil, errors.New("会话已绑定其他职责或任务")
	}
	switch x.Role {
	case "primary", "operations":
		target := &s.Primary
		if x.Role == "operations" {
			target = &s.Operations
		}
		if target.ID != "" && x.ID != target.ID && target.ID != a.Replace {
			return nil, errors.New("更换常驻会话需先核对交接，再提供原会话 ID")
		}
		if x.ID != target.ID && target.ID != "" {
			if e := w.runIdle(target.ID); e != nil {
				return nil, e
			}
		}
		*target = x
	case "research", "review", "troubleshooting", "development":
		if x.Task != "" || x.Role == "development" {
			if err := valid(x.Task); err != nil {
				return nil, err
			}
		}
		idx := slices.IndexFunc(s.Others, func(t session) bool { return t.ID == x.ID })
		if idx >= 0 {
			s.Others[idx] = x
		} else {
			s.Others = append(s.Others, x)
		}
	default:
		return nil, errors.New("无效会话类型")
	}
	return s, w.save(sessionsFile, s)
}

type message struct {
	ID      string `json:"id"`
	Target  string `json:"target"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	Receipt string `json:"receipt"`
}
type recorded struct {
	message `yaml:",inline"`
	Source  string `json:"source"`
	Updated string `json:"updated"`
}

func recordMessage(w *workspace, a message) (any, error) {
	if err := valid(a.ID, a.Target, w.Actor); err != nil {
		return nil, err
	}
	if err := safeText(a.Summary, a.Receipt); err != nil {
		return nil, err
	}
	var s sessions
	if err := w.read(sessionsFile, &s); err != nil {
		return nil, err
	}
	if s.find(w.Actor).ID == "" {
		return nil, errors.New("需要已登记的来源和目标会话")
	}
	path := "local/messages/" + a.ID + ".yaml"
	var old recorded
	if err := optional(w.read(path, &old)); err != nil {
		return nil, err
	}
	if old.ID == "" && s.find(a.Target).ID == "" {
		return nil, errors.New("需要已登记的目标会话")
	}
	if old.ID != "" && (old.ID != a.ID || old.Target != a.Target || old.Summary != a.Summary || !w.canTrack(old)) {
		return nil, errors.New("消息 ID 已被使用")
	}
	stage := []string{"pending", "sent", "started", "done"}
	if !slices.Contains(stage, a.Status) || slices.Index(stage, a.Status) < slices.Index(stage, old.Status) {
		return nil, errors.New("消息状态无效或倒退")
	}
	if a.Status != "pending" && a.Receipt == "" {
		return nil, errors.New("送达与执行需要真实回执")
	}
	if old.Source == "" {
		old.Source = w.Actor
	}
	if old.message == a {
		return old, nil
	}
	r := recorded{a, old.Source, now()}
	return r, w.save(path, r)
}

func messageReceipt(w *workspace, a byID) (any, error) {
	if err := valid(a.ID); err != nil {
		return nil, err
	}
	if err := member(w); err != nil {
		return nil, err
	}
	var r recorded
	if err := w.read("local/messages/"+a.ID+".yaml", &r); err != nil {
		return nil, err
	}
	if r.ID != a.ID || !w.canTrack(r) {
		return nil, errors.New("请由发起方、接收方或主会话核对该请求")
	}
	return r, nil
}

func (w *workspace) canTrack(r recorded) bool {
	if r.Source == w.Actor || r.Target == w.Actor || w.require("primary") == nil {
		return true
	}
	accepted := w.previousActors(w.Actor)
	return accepted[r.Source] || accepted[r.Target]
}
