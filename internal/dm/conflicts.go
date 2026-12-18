package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

type option struct {
	Task     string `json:"task"`
	Rule     string `json:"rule"`
	Source   string `json:"source"`
	Proposed string `json:"proposed_at" yaml:"proposed_at"`
	Revised  string `json:"revised_at" yaml:"revised_at"`
	Revision string `json:"revision"`
	Impact   string `json:"impact"`
}
type conflictArgs struct {
	Type     string   `json:"type"`
	Scope    string   `json:"scope"`
	Options  []option `json:"options"`
	Evidence string   `json:"evidence"`
	Discards bool     `json:"discards_work" yaml:"discards_work"`
}
type dispute struct {
	ID          string       `json:"id"`
	Revision    int          `json:"revision"`
	Report      conflictArgs `json:"report"`
	State       string       `json:"state"`
	Recommended string       `json:"recommended,omitempty"`
	Choice      string       `json:"choice,omitempty"`
	Reason      string       `json:"reason,omitempty"`
	By          string       `json:"by"`
	At          string       `json:"at"`
	Retest      string       `json:"retest,omitempty"`
}

func (x *dispute) save(w *workspace) error {
	x.Revision++
	x.At = now()
	x.By = w.Actor
	if e := w.save(fmt.Sprintf("state/conflicts/history/%s/%06d.yaml", x.ID, x.Revision), x); e != nil {
		return e
	}
	return w.save("state/conflicts/"+x.ID+".yaml", x)
}
func (w *workspace) disputes() ([]dispute, error) {
	p, e := w.db("state", "conflicts")
	if e != nil {
		return nil, e
	}
	dirs, e := os.ReadDir(p)
	if e != nil {
		return nil, e
	}
	list := []dispute{}
	for _, f := range dirs {
		if f.IsDir() || !strings.HasPrefix(f.Name(), "case-") || !strings.HasSuffix(f.Name(), ".yaml") {
			continue
		}
		var d dispute
		if e = w.read("state/conflicts/"+f.Name(), &d); e != nil {
			return nil, e
		}
		if valid(d.ID) != nil || d.ID+".yaml" != f.Name() {
			return nil, errors.New("冲突记录无效")
		}
		list = append(list, d)
	}
	return list, nil
}
func (w *workspace) deliveryClear(id string) error {
	items, e := w.disputes()
	if e != nil {
		return e
	}
	for _, x := range items {
		if x.State == "verified" {
			continue
		}
		for _, o := range x.Report.Options {
			if o.Task == id {
				return fmt.Errorf("需处理交付冲突并复验 %s", x.ID)
			}
		}
	}
	return nil
}
func reportConflict(w *workspace, in conflictArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if e := safeObject(in); e != nil {
		return nil, e
	}
	if in.Scope == "" || in.Evidence == "" || len(in.Options) < 2 || !slices.Contains([]string{"requirement", "technical", "logic"}, in.Type) {
		return nil, errors.New("需注明冲突类型、范围、证据与至少两个选项")
	}
	slices.SortFunc(in.Options, func(a, b option) int { return strings.Compare(a.Task, b.Task) })
	unique := map[string]bool{}
	dates := map[int64]bool{}
	var latest, earliest string
	var high, low time.Time
	known := true
	for _, o := range in.Options {
		if _, e := w.task(o.Task); e != nil {
			return nil, e
		}
		if unique[o.Task] || o.Rule == "" || o.Source == "" || o.Revision == "" {
			return nil, errors.New("需提供不同任务的需求、出处与需求修订")
		}
		unique[o.Task] = true
		d := o.Proposed
		if o.Revised != "" {
			d = o.Revised
		}
		dt, e := time.Parse(time.RFC3339Nano, d)
		if e != nil || dates[dt.UnixNano()] {
			known = false
			continue
		}
		dates[dt.UnixNano()] = true
		if high.IsZero() || dt.After(high) {
			high = dt
			latest = o.Task
		}
		if low.IsZero() || dt.Before(low) {
			low = dt
			earliest = o.Task
		}
	}
	id := "case-" + fingerprint([]any{in.Type, in.Scope, in.Options, in.Discards})[:20]
	var x dispute
	if e := w.read("state/conflicts/"+id+".yaml", &x); e == nil {
		return x, nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	x = dispute{ID: id, Report: in, State: "pending"}
	if in.Type == "requirement" && known {
		x.Recommended = latest
		if w.Config.Conflict.Recommended == "earliest" {
			x.Recommended = earliest
		}
		if !in.Discards && w.require("primary") == nil && slices.Contains([]string{"latest", "earliest"}, w.Config.Conflict.Requirement) {
			x.Choice = latest
			if w.Config.Conflict.Requirement == "earliest" {
				x.Choice = earliest
			}
			x.State = "decided"
			x.Reason = "workspace.yaml conflict.requirement=" + w.Config.Conflict.Requirement
		}
	}
	if e := x.save(w); e != nil {
		return nil, e
	}
	return x, nil
}

type decisionArgs struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Choice   string `json:"choice"`
	Reason   string `json:"reason"`
	Confirm  bool   `json:"confirm"`
	Retest   string `json:"retest"`
}

func resolveConflict(w *workspace, in decisionArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if e := valid(in.ID); e != nil || !strings.HasPrefix(in.ID, "case-") {
		return nil, errors.New("未知冲突 ID")
	}
	if e := safeObject(in); e != nil {
		return nil, e
	}
	var x dispute
	if e := w.read("state/conflicts/"+in.ID+".yaml", &x); e != nil {
		return nil, e
	}
	if e := stale(in.Revision, x.Revision); e != nil {
		return nil, e
	}
	if x.ID != in.ID || x.State == "verified" {
		return nil, errors.New("冲突来源异常或已解决")
	}
	if in.Retest != "" {
		if x.State != "decided" && x.Report.Type == "requirement" {
			return nil, errors.New("先进行业务裁决再复验")
		}
		x.Retest = in.Retest
		x.State = "verified"
	} else {
		if e := approval(in.Confirm); e != nil {
			return nil, e
		}
		found := slices.Contains([]string{"separate", "defer", "custom"}, in.Choice)
		for _, o := range x.Report.Options {
			if o.Task == in.Choice {
				found = true
			}
		}
		if !found || in.Reason == "" {
			return nil, errors.New("需要选择、来源和理由")
		}
		x.State = "decided"
		if in.Choice == "defer" {
			x.State = "deferred"
		} else if in.Choice == "separate" {
			x.State = "separate"
		}
		x.Choice = in.Choice
		x.Reason = in.Reason
	}
	if e := x.save(w); e != nil {
		return nil, e
	}
	if x.Report.Type == "requirement" && x.State == "decided" {
		if e := w.save("memory/current/decisions/"+x.ID+".yaml", x); e != nil {
			return x, e
		}
	}
	return x, nil
}
func listConflicts(w *workspace, _ empty) (any, error) {
	list, e := w.disputes()
	if e != nil {
		return nil, e
	}
	s, e := w.preview()
	if e != nil {
		return nil, e
	}
	gitConflicts := []collision{}
	for _, id := range s.Conflicts {
		if e = valid(id); e != nil {
			return nil, e
		}
		var c collision
		if e = w.read("state/conflicts/"+id+".yaml", &c); e != nil {
			return nil, e
		}
		gitConflicts = append(gitConflicts, c)
	}
	return Object{"reports": list, "merge": gitConflicts}, nil
}
func (w *workspace) filterDisputes(c *composition, blocked map[string]string) error {
	items, e := w.disputes()
	if e != nil {
		return e
	}
	for _, x := range items {
		if x.State == "verified" || x.State == "decided" || x.Report.Type == "technical" {
			continue
		}
		involved := map[string]bool{}
		for _, o := range x.Report.Options {
			if _, ok := c.find(o.Task); ok {
				involved[o.Task] = true
			}
		}
		if len(involved) < 2 {
			continue
		}
		s, e := w.preview()
		if e != nil {
			return e
		}
		filtered := []inputTask{}
		for _, t := range c.Tasks {
			if !involved[t.ID] {
				filtered = append(filtered, t)
				continue
			}
			blocked[t.ID] = "待协调 " + x.ID
			if s.Current != nil {
				if prior, ok := s.Current.Input.find(t.ID); ok {
					filtered = append(filtered, prior)
				}
			}
		}
		c.Tasks = filtered
	}
	return nil
}
