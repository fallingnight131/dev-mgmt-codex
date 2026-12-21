package dm

import (
	"errors"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type rotationPolicy struct {
	Mode      string `json:"mode"`
	Evaluate  int    `json:"evaluate_after_turns" yaml:"evaluate_after_turns"`
	Recommend int    `json:"recommend_after_turns" yaml:"recommend_after_turns"`
}

type rotationThreshold struct {
	Evaluate  int `json:"evaluate"`
	Recommend int `json:"recommend"`
}

type rotationMetrics struct {
	Compactions rotationThreshold `json:"compactions"`
	Tools       rotationThreshold `json:"tools"`
	Characters  rotationThreshold `json:"output_chars" yaml:"output_chars"`
	ImageTurns  rotationThreshold `json:"image_turns" yaml:"image_turns"`
}

// Previously generated workspace files spell out the old defaults. Only
// upgrade unchanged pairs under the old "images" key. An explicit
// "image_turns" opts into the new schema, including any deliberate overrides.
func (m *rotationMetrics) UnmarshalYAML(node *yaml.Node) error {
	type metrics rotationMetrics
	var legacy, current bool
	for i := 0; i+1 < len(node.Content); i += 2 {
		switch node.Content[i].Value {
		case "images":
			legacy = true
		case "image_turns":
			current = true
		}
	}
	if !legacy {
		return node.Decode((*metrics)(m))
	}
	if current {
		return errors.New("请只配置 image_turns，移除旧的 images 指标")
	}

	// Merge partial overrides with their original defaults first.
	old := rotationMetrics{rotationThreshold{3, 6}, rotationThreshold{500, 1000}, rotationThreshold{100000, 200000}, rotationThreshold{40, 80}}
	input := struct {
		Values metrics           `yaml:",inline"`
		Images rotationThreshold `yaml:"images"`
	}{metrics(old), old.ImageTurns}
	if err := node.Decode(&input); err != nil {
		return err
	}
	if input.Values.Compactions != old.Compactions {
		m.Compactions = input.Values.Compactions
	}
	if input.Values.Tools != old.Tools {
		m.Tools = input.Values.Tools
	}
	if input.Values.Characters != old.Characters {
		m.Characters = input.Values.Characters
	}
	if input.Images != old.ImageTurns {
		m.ImageTurns = input.Images
	}
	return nil
}

type rotationTrigger struct {
	Metric string `json:"metric"`
	Value  int    `json:"value"`
	rotationThreshold
}

func (m rotationMetrics) measurements(u rotationUsage) []rotationTrigger {
	return []rotationTrigger{
		{"compactions", u.Compactions, m.Compactions},
		{"tools", u.Tools, m.Tools},
		{"output_chars", u.Characters, m.Characters},
		{"image_turns", u.ImageTurns, m.ImageTurns},
	}
}

type rotationConfig struct {
	Enabled         bool            `json:"enabled"`
	Confirm         bool            `yaml:"require_confirmation" json:"require_confirmation"`
	Archive         bool            `yaml:"archive_after_handoff" json:"archive_after_handoff"`
	Cooldown        int             `yaml:"reminder_cooldown_turns" json:"reminder_cooldown_turns"`
	Metrics         rotationMetrics `json:"metrics"`
	Primary         rotationPolicy  `json:"primary"`
	Operations      rotationPolicy  `json:"operations"`
	Development     rotationPolicy  `json:"development"`
	Research        rotationPolicy  `json:"research"`
	Review          rotationPolicy  `json:"review"`
	Troubleshooting rotationPolicy  `json:"troubleshooting"`
}

func (c rotationConfig) policies() map[string]rotationPolicy {
	return map[string]rotationPolicy{"primary": c.Primary, "operations": c.Operations, "development": c.Development, "research": c.Research, "review": c.Review, "troubleshooting": c.Troubleshooting}
}
func (c rotationConfig) validate() error {
	if !c.Confirm || c.Cooldown < 1 || c.Cooldown > 1000000 {
		return errors.New("轮换需要用户确认，提醒间隔应为 1 到 1000000 轮")
	}
	for _, m := range c.Metrics.measurements(rotationUsage{}) {
		if m.Evaluate < 0 || m.Recommend < m.Evaluate || (m.Evaluate == 0 && m.Recommend != 0) {
			return errors.New("轮换指标 " + m.Metric + " 的第一阶段阈值须为正数且不高于第二阶段，或两者均为 0 以停用")
		}
	}
	for _, p := range c.policies() {
		if p.Mode == "manual" {
			continue
		}
		if (p.Mode != "proactive" && p.Mode != "adaptive") || p.Evaluate < 1 || p.Recommend < p.Evaluate {
			return errors.New("轮换策略需使用 manual，或为 proactive、adaptive 设置正数第一阶段阈值和不低于它的第二阶段阈值")
		}
	}
	return nil
}

// The desktop supplies completed user turns, never a transcript. Cursor CAS
// rejects lost pages. A digest per turn also tolerates overlapping pagination.
type turnSample struct {
	ID          string   `json:"id"`
	Tools       int      `json:"tools"`
	ToolCallIDs []string `json:"tool_call_ids,omitempty"`
	Characters  int      `json:"output_chars"`
	Images      int      `json:"images"`
	Compactions int      `json:"compactions"`
}
type rotationCheck struct {
	Session    string       `json:"session"`
	PromptTurn string       `json:"prompt_turn"`
	After      string       `json:"after"`
	Backfill   bool         `json:"backfill"`
	Turns      []turnSample `json:"turns"`
	Complete   bool         `json:"complete"`
	Milestone  string       `json:"milestone"`
	Signals    []string     `json:"signals"`
	Busy       string       `json:"busy"`
	Manual     bool         `json:"manual"`
}

// A hook can precede the desktop's history page, and either can be
// retried. Per-turn maxima make partial observations order independent.
type observedTurn struct {
	Counted     bool `yaml:"counted,omitempty"`
	Tools       int  `yaml:"tools,omitempty"`
	Characters  int  `yaml:"chars,omitempty"`
	Images      int  `yaml:"images,omitempty"`
	Compactions int  `yaml:"compactions,omitempty"`
}
type rotationUsage struct {
	Revision    int                     `json:"revision"`
	Last        string                  `json:"last_turn" yaml:"last_turn"`
	Seen        map[string]observedTurn `json:"-" yaml:"seen,omitempty"`
	Turns       int                     `json:"turns"`
	Tools       int                     `json:"tools"`
	Characters  int                     `json:"output_chars" yaml:"output_chars"`
	Images      int                     `json:"images"`
	ImageTurns  int                     `json:"image_turns" yaml:"image_turns"`
	Compactions int                     `json:"compactions"`
	Complete    bool                    `json:"complete"`
	Milestone   string                  `json:"milestone"`
	Wait        string                  `json:"deferred"`
	Until       int                     `json:"remind_after" yaml:"remind_after"`
	Reminder    rotationReminder        `json:"rotation_reminder" yaml:"rotation_reminder"`
}

const usageFile = rotationDir + "activity.yaml"

type usageIndex map[string]rotationUsage

func (w *workspace) usage() (usageIndex, error) {
	var u usageIndex
	e := optional(w.read(usageFile, &u))
	if u == nil {
		u = usageIndex{}
	}
	for id, v := range u {
		if !v.Reminder.valid(v.Revision) {
			return nil, errors.New("会话提醒记录异常，请核对 activity.yaml，保留现场")
		}
		// v0.4.0 stored image counts per turn. Never interpret the raw
		// total as a number of turns when individual records are missing.
		if v.Images > 0 && v.ImageTurns == 0 {
			for _, t := range v.Seen {
				if t.Counted && t.Images > 0 {
					v.ImageTurns++
				}
			}
			u[id] = v
		}
	}
	return u, e
}
func (u *rotationUsage) observe(a rotationCheck) error {
	if len(a.Turns) > 128 || a.After != u.Last || (a.Backfill && a.After == "") {
		return errors.New("轮次游标已变化或批次无效，请从 last_turn 之后按时间顺序补录，单批最多 128 轮")
	}
	if u.Seen == nil {
		u.Seen = map[string]observedTurn{}
	}
	for _, t := range a.Turns {
		if t.ToolCallIDs != nil {
			// Each sample describes the entire observed turn. Count one
			// call even if its start, progress and result all have entries.
			if t.Tools != 0 || valid(t.ToolCallIDs...) != nil {
				return errors.New("请为同一轮提供有效的 tool_call_ids 或已去重的 tools 总数，不能同时提供")
			}
			ids := make(map[string]struct{}, len(t.ToolCallIDs))
			for _, id := range t.ToolCallIDs {
				ids[id] = struct{}{}
			}
			t.Tools = len(ids)
		}
		if valid(t.ID) != nil || min(t.Tools, t.Images, t.Compactions, t.Characters) < 0 || max(t.Tools, t.Images, t.Compactions, t.Characters) > 1_000_000_000 {
			return errors.New("轮次 ID 或统计值无效")
		}
		k := digest([]byte(t.ID))
		prev := u.Seen[k]
		if !prev.Counted {
			u.Turns++
			if !a.Backfill {
				u.Last = t.ID
			}
		}
		next := observedTurn{true, max(t.Tools, prev.Tools), max(t.Characters, prev.Characters), max(t.Images, prev.Images), max(t.Compactions, prev.Compactions)}
		u.Seen[k] = next
		u.Tools += next.Tools - prev.Tools
		if prev.Images == 0 && next.Images > 0 {
			u.ImageTurns++
		}
		u.Images += next.Images - prev.Images
		u.Characters += next.Characters - prev.Characters
		u.Compactions += next.Compactions - prev.Compactions
	}
	u.Complete = u.Complete || a.Complete
	if a.Milestone != "" && a.Milestone != u.Milestone {
		u.Milestone = a.Milestone
		if u.Wait == "stage" {
			u.Wait = "due"
		}
	}
	if u.Wait == "later" && u.Turns >= u.Until {
		u.Wait = "due"
	}
	return nil
}

// threshold returns only the highest unanswered stage. No single metric
// owns a stage, and admitting more evidence must never reopen a decision.
func (c rotationConfig) threshold(s session, u rotationUsage) (int, []rotationTrigger) {
	p := c.policies()[s.Role]
	hits := []rotationTrigger{}
	if !c.Enabled || p.Mode == "manual" || u.Reminder.CompletedStage == 2 || u.Wait == "mute" || u.Wait == "stage" || u.Wait == "later" {
		return 0, hits
	}
	stage := 0
	turns := rotationTrigger{"turns", u.Turns, rotationThreshold{p.Evaluate, p.Recommend}}
	for _, m := range append([]rotationTrigger{turns}, c.Metrics.measurements(u)...) {
		if m.Evaluate == 0 || m.Value < m.Evaluate {
			continue
		}
		n := 1
		if m.Value >= m.Recommend {
			n = 2
		}
		if n <= u.Reminder.CompletedStage || n < stage {
			continue
		}
		if n > stage {
			stage, hits = n, hits[:0]
		}
		hits = append(hits, m)
	}
	if stage == 0 && u.Wait == "due" {
		// Honour an explicit deferral made before two-stage reminders.
		stage = u.Reminder.CompletedStage + 1
	}
	return stage, hits
}

func (c rotationConfig) advice(s session, u rotationUsage, a rotationCheck, busy string) Object {
	p := c.policies()[s.Role]
	pending, triggers := c.threshold(s, u)
	u.Reminder.PendingStage = pending
	stage, level, reason := pending, "none", "below_threshold"
	switch {
	case a.Manual:
		stage, level, reason = 0, "recommend", "requested"
	case !c.Enabled || p.Mode == "manual":
		reason = "manual_only"
	case stage > 0:
		level, reason = "recommend", "deferred_reminder"
		if stage == 2 {
			level = "strong"
		}
		if len(triggers) > 0 {
			reason = triggers[0].Metric
		}
		if len(triggers) > 1 {
			reason = "multiple_metrics"
		}
	case len(a.Signals) > 0:
		// A direct complaint is a one-turn conversation, never a reset.
		level, reason = "recommend", a.Signals[0]
	case u.Wait != "":
		reason = u.Wait
	case u.Reminder.CompletedStage == 2:
		reason = "completed"
	case u.Reminder.CompletedStage == 1:
		reason = "waiting_second_stage"
	}
	if !a.Manual && a.PromptTurn != "" && u.Reminder.LastPrompt == digest([]byte(a.PromptTurn)) {
		busy = "already_prompted"
	}
	return Object{"session": s.ID, "role": s.Role, "usage": u, "estimated": !u.Complete, "policy": p, "level": level, "reason": reason,
		"stage": stage, "triggers": triggers, "prompt": level != "none" && busy == "", "blocked_by": busy, "suggest_archive": c.Archive}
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
	s, e := w.managedSession(a.Session)
	if e != nil {
		return nil, e
	}
	for _, sig := range a.Signals {
		if !slices.Contains([]string{"latency", "large_history", "quality"}, sig) {
			return nil, errors.New("未知的轮换信号")
		}
	}
	if a.Milestone != "" && valid(a.Milestone) != nil || a.PromptTurn != "" && valid(a.PromptTurn) != nil || safeObject(a) != nil {
		return nil, errors.New("请使用脱敏的阶段标识和轮次数据")
	}
	all, e := w.usage()
	if e != nil {
		return nil, e
	}
	u := all[s.ID]
	changed := false
	if len(a.Turns) > 0 || a.Complete || a.Milestone != "" {
		before := fingerprint(u)
		if e = u.observe(a); e != nil {
			return nil, e
		}
		changed = before != fingerprint(u)
	}
	busy := strings.TrimSpace(a.Busy)
	b, e := w.rotations()
	if e != nil {
		return nil, e
	}
	if b.involves(s.ID) {
		busy = "rotation"
	}
	advice := w.rotationAdvice(s, u, a, busy)
	u = advice["usage"].(rotationUsage)
	claimed := a.PromptTurn != "" && !a.Manual && advice["prompt"] == true
	if claimed {
		u.Reminder.offer(w.Actor, a.PromptTurn, u.Revision+1, advice)
	}
	if changed || claimed {
		u.Revision++
		all[s.ID] = u
		if e = w.save(usageFile, all); e != nil {
			return nil, e
		}
	}
	advice["usage"], advice["claimed"] = u, claimed
	advice["metrics"] = w.Config.Rotation.Metrics
	return advice, nil
}

func (w *workspace) rotationAdvice(s session, u rotationUsage, a rotationCheck, busy string) Object {
	advice := w.Config.Rotation.advice(s, u, a, busy)
	if advice["prompt"] == true {
		if err := w.promptSafety(s); err != nil {
			advice["blocked_by"], advice["prompt"] = err.Error(), false
		}
	}
	return advice
}

type rotationDefer struct {
	Session  string `json:"session"`
	Revision int    `json:"revision"`
	Choice   string `json:"choice"`
	Confirm  bool   `json:"confirm"`
}

func deferRotation(w *workspace, a rotationDefer) (any, error) {
	if e := approval(a.Confirm); e != nil {
		return nil, e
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
	if e = stale(a.Revision, u.Revision); e != nil {
		return nil, e
	}
	u.Wait, u.Until = a.Choice, 0
	switch a.Choice {
	case "stage", "mute":
	case "later":
		u.Until = u.Turns + w.Config.Rotation.Cooldown
	case "reset":
		u.Wait = ""
		u.Reminder = rotationReminder{LastPrompt: u.Reminder.LastPrompt}
	default:
		return nil, errors.New("请选择 stage、later、mute 或 reset")
	}
	u.Reminder.Offer = nil
	u.Reminder.PendingStage, _ = w.Config.Rotation.threshold(s, u)
	u.Revision++
	all[s.ID] = u
	return u, w.save(usageFile, all)
}
