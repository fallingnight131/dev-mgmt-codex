package dm

import "errors"

// LastPrompt is a digest of the current user turn, not the last completed
// assistant turn. A retry never needs a successful Stop from the prior turn.
type rotationReminder struct {
	CompletedStage int            `json:"completed_stage" yaml:"completed_stage"`
	PendingStage   int            `json:"pending_stage" yaml:"pending_stage"`
	LastDecision   string         `json:"last_decision,omitempty" yaml:"last_decision,omitempty"`
	DecidedAt      string         `json:"decided_at,omitempty" yaml:"decided_at,omitempty"`
	DecidedAtTurn  int            `json:"decided_at_turn,omitempty" yaml:"decided_at_turn,omitempty"`
	TriggeredBy    []string       `json:"triggered_by,omitempty" yaml:"triggered_by,omitempty"`
	LastPrompt     string         `json:"-" yaml:"last_prompt_hash,omitempty"`
	Offer          *rotationOffer `json:"-" yaml:"offer,omitempty"`
}

// A receipt binds the answer to the actual prompt. A background Stop or
// compaction may advance usage.revision while the user considers a choice.
type rotationOffer struct {
	Actor    string
	Stage    int
	Revision int
	Reasons  []string
}

func (r rotationReminder) valid(revision int) bool {
	if min(r.CompletedStage, r.PendingStage) < 0 || max(r.CompletedStage, r.PendingStage) > 2 ||
		r.PendingStage != 0 && r.PendingStage <= r.CompletedStage ||
		r.LastDecision != "" && r.LastDecision != "continue" && r.LastDecision != "rotate" {
		return false
	}
	o := r.Offer
	return o == nil || valid(o.Actor) == nil && o.Revision > 0 && o.Revision <= revision && len(r.LastPrompt) == 64 &&
		(o.Stage == 0 || o.Stage > r.CompletedStage && o.Stage <= 2)
}

func (r *rotationReminder) offer(actor, turn string, revision int, advice Object) {
	r.LastPrompt = digest([]byte(turn))
	o := &rotationOffer{Actor: actor, Stage: advice["stage"].(int), Revision: revision}
	for _, t := range advice["triggers"].([]rotationTrigger) {
		o.Reasons = append(o.Reasons, t.Metric)
	}
	if len(o.Reasons) == 0 {
		o.Reasons = []string{advice["reason"].(string)}
	}
	r.Offer = o
}

type rotationDecision struct {
	Session    string `json:"session"`
	PromptTurn string `json:"prompt_turn"`
	Revision   int    `json:"revision"`
	Stage      int    `json:"stage"`
	Choice     string `json:"choice"`
	Confirm    bool   `json:"confirm"`
}

// This records only what the user chose. Even "rotate" grants no authority
// to change a writer, create a thread or archive the current one.
func decideRotation(w *workspace, a rotationDecision) (any, error) {
	if e := approval(a.Confirm); e != nil {
		return nil, e
	}
	if valid(a.PromptTurn) != nil || (a.Choice != "continue" && a.Choice != "rotate") {
		return nil, errors.New("需要实际弹框轮次与明确的 continue 或 rotate 答复，漏答时请勿登记")
	}
	s, e := w.managedSession(a.Session)
	if e != nil {
		return nil, e
	}
	all, e := w.usage()
	if e != nil {
		return nil, e
	}
	u := all[s.ID]
	r := &u.Reminder
	o := r.Offer
	if o == nil || o.Actor != w.Actor || o.Stage != a.Stage || o.Revision != a.Revision || r.LastPrompt != digest([]byte(a.PromptTurn)) {
		return nil, errors.New("STALE_REVISION 请核对会话、弹框轮次、阶段和回执，禁止代答或重放旧选择")
	}
	b, e := w.rotations()
	if e != nil {
		return nil, e
	}
	if b.involves(s.ID) {
		return nil, errors.New("正在交接，请先核对轮换状态")
	}
	if o.Stage > 0 {
		r.CompletedStage = o.Stage
		u.Wait, u.Until = "", 0
	}
	r.LastDecision, r.DecidedAt, r.DecidedAtTurn = a.Choice, now(), u.Turns
	r.TriggeredBy, r.Offer = o.Reasons, nil
	r.PendingStage, _ = w.Config.Rotation.threshold(s, u)
	u.Revision++
	all[s.ID] = u
	return u, w.save(usageFile, all)
}
