package dm

import "errors"

// Old workspaces can retain their reminder settings and activity history.
// Neither is read when deciding whether to prepare a handoff.
type rotationConfig struct {
	Archive bool `yaml:"archive_after_handoff" json:"archive_after_handoff"`
}

func (w *workspace) managedSession(id string) (session, error) {
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return session{}, e
	}
	if id == "" {
		id = w.Actor
	}
	x := s.find(id)
	if x.ID == "" || (w.Actor != id && w.Actor != s.Primary.ID) || w.Actor == "" {
		return session{}, errors.New("需要当前已绑定会话或项目主会话")
	}
	return x, nil
}

func checkRotation(w *workspace, a rotationCheck) (any, error) {
	x, e := w.managedSession(a.Session)
	if e != nil {
		return nil, e
	}
	b, e := w.rotations()
	if e != nil {
		return nil, e
	}
	out := Object{"session": x.ID, "mode": "manual", "prompt": false, "claimed": false, "handover": b.involves(x.ID), "read_only": b.frozen(x.ID)}
	if b.involves(x.ID) {
		out["blocked_by"] = "rotation"
	} else if a.Manual {
		if e := w.promptSafety(x); e != nil {
			out["blocked_by"] = e.Error()
		}
	}
	return out, nil
}
