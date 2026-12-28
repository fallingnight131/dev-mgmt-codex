package dm

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type figureQuery struct {
	ID       string `json:"id" yaml:"id"`
	Version  int    `json:"version" yaml:"version"`
	Query    string `json:"query" yaml:"query"`
	Task     string `json:"task" yaml:"task"`
	Category string `json:"category" yaml:"category"`
	State    string `json:"state" yaml:"state"`
	Session  string `json:"session" yaml:"session"`
	Branch   string `json:"branch" yaml:"branch"`
	Tag      string `json:"tag" yaml:"tag"`
	Since    string `json:"since" yaml:"since"`
	Until    string `json:"until" yaml:"until"`
	Shown    bool   `json:"shown" yaml:"shown"`
	History  bool   `json:"history" yaml:"history"`
	Limit    int    `json:"limit" yaml:"limit"`
}
type figureRef struct {
	ID      string `json:"id" yaml:"id"`
	Version int    `json:"version" yaml:"version"`
}
type figureReview struct {
	figureRef
	Revision   int      `json:"revision" yaml:"revision"`
	State      string   `json:"state" yaml:"state"`
	Reason     string   `json:"reason" yaml:"reason"`
	Confirm    bool     `json:"confirm" yaml:"confirm"`
	Keep       bool     `json:"keep" yaml:"keep"`
	Evidence   []string `json:"evidence" yaml:"evidence"`
	Memory     []string `json:"memory" yaml:"memory"`
	References []string `json:"references" yaml:"references"`
}

func figureText(row figureRow) string {
	// Search only descriptions, file names and provenance. Don't read the source
	// of a linked page, run a script, or index raw conversations.
	b, _ := json.Marshal(row)
	return strings.ToLower(string(b))
}
func (q figureQuery) matches(row figureRow) bool {
	v := row.Version
	if q.Version > 0 && v.Number != q.Version || q.ID != "" && row.ID != q.ID || q.Task != "" && row.Task != q.Task || q.Category != "" && row.Category != q.Category || q.State != "" && v.State != q.State || q.Tag != "" && !slices.Contains(row.Tags, q.Tag) || q.Branch != "" && v.Branch != q.Branch {
		return false
	}
	if q.Shown {
		if v.LastSeen == "" || q.Session != "" && v.Shown[q.Session] == "" {
			return false
		}
	} else if q.Session != "" && v.Session != q.Session {
		return false
	}
	if q.Since != "" && v.At < q.Since || q.Until != "" && v.At >= q.Until {
		return false
	}
	if !q.History && q.State == "" && q.Version == 0 && q.ID == "" && !q.Shown && (v.State == "archived" || v.State == "stale" || row.Availability == "removed") {
		return false
	}
	if q.Query != "" {
		corpus := figureText(row)
		for _, word := range strings.Fields(strings.ToLower(q.Query)) {
			if !strings.Contains(corpus, word) {
				return false
			}
		}
	}
	return true
}

func (w *workspace) figureRows(a assets, q figureQuery) []figureRow {
	list := []figureRow{}
	for _, id := range keys(a.Figures) {
		if q.ID != "" && id != q.ID {
			continue
		}
		f := a.Figures[id]
		for _, v := range f.Versions {
			r := w.figureRow(a, f, v)
			if q.matches(r) {
				list = append(list, r)
			}
		}
	}
	score := func(r figureRow) string {
		v := r.Version
		if q.Shown {
			if q.Session != "" {
				return v.Shown[q.Session]
			}
			return v.LastSeen
		}
		return map[string]string{"current": "5", "draft": "4", "pending": "3", "stale": "2", "archived": "1"}[v.State] + v.At
	}
	slices.SortStableFunc(list, func(a, b figureRow) int { return strings.Compare(score(b), score(a)) })
	return list
}

func findFigures(w *workspace, q figureQuery) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	for _, s := range []string{q.Since, q.Until} {
		if s != "" {
			if _, err := time.Parse(time.DateOnly, s); err != nil {
				return nil, errors.New("日期使用 YYYY-MM-DD，截止日不含当天")
			}
		}
	}
	if q.Version < 0 || q.Limit < 0 {
		return nil, errors.New("版本和条数不能为负")
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	changes := w.checkFigures(a, false, q.ID)
	list := w.figureRows(a, q)
	n := len(list)
	if q.Limit > 0 && n > q.Limit {
		list = list[:q.Limit]
	}
	return Object{"items": list, "total": n, "pending_changes": changes}, nil
}
func (w *workspace) selectFigure(a assets, r figureRef) (figureRow, error) {
	f := a.Figures[r.ID]
	if r.Version == 0 && f != nil {
		r.Version = f.Current
	}
	v := f.version(r.Version)
	if v == nil {
		return figureRow{}, errors.New("未找到指定版本或尚无当前版，请用 figure find 核对")
	}
	row := w.figureRow(a, f, v)
	if row.Availability != "available" {
		return row, fmt.Errorf("原件不可用 %s %s", row.Availability, row.Warning)
	}
	return row, nil
}
func (v *edition) markShown(session, at string) {
	if v.Shown == nil {
		v.Shown = map[string]string{}
	}
	if at > v.LastSeen {
		v.LastSeen = at
	}
	if at > v.Shown[session] {
		v.Shown[session] = at
	}
}
func showFigure(w *workspace, r figureRef) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	changed := w.checkFigures(a, true, r.ID)
	row, e := w.selectFigure(a, r)
	if e != nil {
		if changed > 0 && w.save(artifactFile, a) == nil {
			_ = w.publishGallery(a)
		}
		return nil, e
	}
	v := row.Version
	v.markShown(w.Actor, now())
	return w.commitFigure(a, a.Figures[r.ID], v, false, "")
}

type figurePair struct {
	Left  figureRef `json:"left" yaml:"left"`
	Right figureRef `json:"right" yaml:"right"`
}

func compareFigures(w *workspace, p figurePair) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	w.checkFigures(a, false, p.Left.ID, p.Right.ID)
	l, e := w.selectFigure(a, p.Left)
	if e != nil {
		return nil, e
	}
	r, e := w.selectFigure(a, p.Right)
	if e != nil {
		return nil, e
	}
	if l.Version == r.Version {
		return nil, errors.New("请选择两个不同图片版本")
	}
	return Object{"left": l, "right": r, "same_files": sameFigureFiles(l.Files, r.Files), "same_source": l.Version.Source == r.Version.Source}, nil
}
func reviewFigure(w *workspace, in figureReview) (any, error) {
	if !in.Confirm || !allPresent(in.Reason) || safeObject(in) != nil {
		return nil, errors.New("需要核实版本、变更理由和明确确认")
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	f := a.Figures[in.ID]
	v := f.version(in.Version)
	if v == nil || f.Revision != in.Revision {
		return nil, errors.New("图册版本已变化，请重新核对")
	}
	if e = w.figureOwner(f.Task); e != nil {
		return nil, e
	}
	if in.State == "" {
		if !in.Keep && in.References == nil || in.Evidence != nil || in.Memory != nil {
			return nil, errors.New("仅保留或更新引用时请勿变更依据")
		}
		if in.References != nil {
			v.References = in.References
		}
		v.Keep = v.Keep || in.Keep
		f.Revision++
		w.checkFigures(a, true)
		return w.commitFigure(a, f, v, false, "")
	}
	if !slices.Contains([]string{"draft", "current", "stale", "archived", "pending"}, in.State) {
		return nil, errors.New("未知的图册状态")
	}
	if in.State == "current" || in.State == "draft" {
		if _, e = w.selectFigure(a, in.figureRef); e != nil {
			return nil, e
		}
		if in.Evidence == nil {
			in.Evidence = keys(v.Evidence)
		}
		if in.Memory == nil {
			in.Memory = keys(v.Memory)
		}
		v.Evidence, v.Memory, e = w.figureBasis(in.Evidence, in.Memory)
		if e != nil {
			return nil, e
		}
	}
	if in.State == "current" {
		if old := f.version(f.Current); old != nil && old != v {
			old.State = "archived"
			old.Reason = "被 " + f.ref(v.Number) + " 替代"
		}
		f.Current = v.Number
		v.Keep = true
	} else if f.Current == v.Number {
		f.Current = 0
	}
	if in.References != nil {
		v.References = in.References
	}
	v.State = in.State
	v.Reason = in.Reason
	v.Keep = v.Keep || in.Keep
	f.Revision++
	return w.commitFigure(a, f, v, false, "")
}

func maintainFigures(w *workspace, _ empty) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	n := w.checkFigures(a, true)
	if n > 0 {
		if e = w.save(artifactFile, a); e != nil {
			return nil, e
		}
	}
	return w.galleryReceipt(a, Object{"changed": n, "count": len(a.Figures)}), nil
}
func gallery(w *workspace, args empty) (any, error) { return maintainFigures(w, args) }
