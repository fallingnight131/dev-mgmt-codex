package dm

import (
	"errors"
	"slices"
	"strings"
)

const desktopFile = "local/initialization-sessions.yaml"
const primaryTitle = "主工作会话"

// The CLI has no access to Codex's sidebar. Keep the approved scope, the
// desktop observation and the logical role separate. Never infer one from another.
type desktopPlan struct {
	Title      string   `json:"title"`
	Operations string   `json:"operations"`
	History    string   `json:"history"`
	Inventory  []string `json:"inventory"`
	Selected   []string `json:"selected,omitempty" yaml:"selected,omitempty"`
}

func desktopQuestions() []initQuestion {
	return []initQuestion{
		{ID: "title", Subject: "将当前主工作会话的侧栏标题同步为「主工作会话」？", Options: []string{"rename", "keep"}},
		{ID: "operations", Subject: "复用已有运维管理会话，缺少时创建并绑定？", Options: []string{"bind", "skip"}},
		{ID: "history", Subject: "已列出的旧会话完成记忆提取、原图核实和任务交接后，如何归档？", Options: []string{"archive_verified", "selected", "keep"}},
	}
}

func (p desktopPlan) check(primary, ops string) error {
	if !slices.Contains([]string{"rename", "keep"}, p.Title) || !slices.Contains([]string{"bind", "skip"}, p.Operations) || !slices.Contains([]string{"archive_verified", "selected", "keep"}, p.History) || p.Inventory == nil {
		return errors.New("请明确主会话标题、运维会话和历史归档范围，并提供旧会话清单（无历史时传空数组）")
	}
	if (p.History == "selected") != (len(p.Selected) > 0) {
		return errors.New("按清单归档需单独填写选中的旧会话")
	}
	for i, id := range p.Inventory {
		if valid(id) != nil || slices.Contains(p.Inventory[:i], id) || id == primary || id == ops {
			return errors.New("旧会话清单重复、无效或包含常驻会话")
		}
	}
	for i, id := range p.Selected {
		if !slices.Contains(p.Inventory, id) || slices.Contains(p.Selected[:i], id) {
			return errors.New("归档条目重复或不在本次盘点清单")
		}
	}
	return nil
}

func (p desktopPlan) includes(id string) bool {
	return p.History == "archive_verified" && slices.Contains(p.Inventory, id) || p.History == "selected" && slices.Contains(p.Selected, id)
}

type desktopRecord struct {
	Primary  string      `json:"primary"`
	Plan     desktopPlan `json:"plan"`
	Observed string      `json:"observed_title,omitempty" yaml:"observed_title,omitempty"`
	Receipt  string      `json:"receipt,omitempty" yaml:"receipt,omitempty"`
}

func (w *workspace) desktopRecord() (desktopRecord, error) {
	var d desktopRecord
	err := optional(w.read(desktopFile, &d))
	return d, err
}

type desktopInput struct {
	Plan     *desktopPlan `json:"desktop"`
	Primary  string       `json:"primary"`
	Observed string       `json:"observed_title"`
	Receipt  string       `json:"receipt"`
	Confirm  bool         `json:"confirm"`
}

// No input is a read-only checklist. A new scope requires a fresh primary
// observation. Only client tools can change titles or archive actual chats.
func initSessions(w *workspace, a desktopInput) (any, error) {
	var s sessions
	if err := w.read(sessionsFile, &s); err != nil {
		return nil, err
	}
	old, err := w.desktopRecord()
	if err != nil {
		return nil, err
	}
	if a != (desktopInput{}) {
		if err = w.require("primary"); err != nil {
			return nil, err
		}
		if err = approval(a.Confirm); err != nil {
			return nil, err
		}
		if a.Primary != s.Primary.ID || safeObject(a) != nil {
			return nil, errors.New("请核对当前主工作会话 ID 并脱敏")
		}
		if a.Plan != nil {
			if err = a.Plan.check(s.Primary.ID, s.Operations.ID); err != nil {
				return nil, err
			}
			if old.Primary != a.Primary || fingerprint(old.Plan) != fingerprint(a.Plan) {
				old = desktopRecord{Primary: a.Primary, Plan: *a.Plan}
			}
		}
		if a.Observed != "" || a.Receipt != "" || a.Plan == nil {
			if old.Primary != a.Primary || strings.TrimSpace(a.Receipt) == "" || strings.TrimSpace(a.Observed) == "" || old.Plan.Title == "rename" && a.Observed != primaryTitle {
				return nil, errors.New("请先核实桌面端主会话标题并记录实际回执")
			}
			old.Observed, old.Receipt = a.Observed, a.Receipt
		}
		if err = w.save(desktopFile, old); err != nil {
			return nil, err
		}
	}
	var history map[string]historical
	if err = optional(w.read("local/history.yaml", &history)); err != nil {
		return nil, err
	}
	// A late image import, lost file or failed verification invalidates an
	// earlier clearance. Do not move these sessions to ready_to_archive.
	for id, h := range history {
		if h.State == "verified" && h.Clear && old.Plan.includes(id) && w.pictureClear(session{ID: id}) != nil {
			h.Clear = false
			history[id] = h
		}
	}
	return desktopChecklist(old, s, history), nil
}

func desktopChecklist(d desktopRecord, s sessions, history map[string]historical) Object {
	result := Object{"primary": s.Primary.ID, "operations": s.Operations.ID, "expected_title": primaryTitle, "state": "needs_choices", "questions": desktopQuestions()}
	if d.Primary == "" || d.Primary != s.Primary.ID || d.Plan.check(s.Primary.ID, s.Operations.ID) != nil {
		return result
	}
	result["policy"] = d.Plan
	result["observed_title"] = d.Observed
	result["title_verified"] = d.Receipt != "" && d.Observed != "" && (d.Plan.Title == "keep" || d.Observed == primaryTitle)
	result["operations_pending"] = d.Plan.Operations == "bind" && s.Operations.ID == ""
	groups := map[string][]string{"to_review": {}, "ready_to_archive": {}, "blocked": {}, "retained": {}, "archived": {}, "already_archived": {}}
	for _, id := range d.Plan.Inventory {
		h := history[id]
		bucket := "to_review"
		switch {
		case s.find(id).ID != "":
			bucket = "retained"
		case (h.State == "archived" || h.State == "already_archived") && strings.TrimSpace(h.Receipt) != "":
			bucket = h.State
		case h.State == "blocked":
			bucket = "blocked"
		case h.State == "verified" && strings.TrimSpace(h.Cursor) != "" && strings.TrimSpace(h.Evidence) != "":
			switch {
			case !d.Plan.includes(id):
				bucket = "retained"
			case !h.Clear:
				bucket = "blocked"
			default:
				bucket = "ready_to_archive"
			}
		}
		groups[bucket] = append(groups[bucket], id)
	}
	result["history"] = groups
	result["state"] = "complete"
	if result["title_verified"] != true || result["operations_pending"] == true || len(groups["to_review"])+len(groups["ready_to_archive"])+len(groups["blocked"]) > 0 {
		result["state"] = "pending"
	}
	return result
}
