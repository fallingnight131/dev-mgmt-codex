package dm

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type researchQuery struct {
	ID    string `json:"id"`
	Query string `json:"query"`
	Limit int    `json:"limit"`
}

type researchHit struct {
	ID        string         `json:"id,omitempty"`
	Title     string         `json:"title,omitempty"`
	Topic     string         `json:"topic,omitempty"`
	Source    string         `json:"source"`
	State     string         `json:"state,omitempty"`
	Updated   string         `json:"updated,omitempty"`
	Path      string         `json:"path,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Files     []researchFile `json:"files,omitempty"`
	Integrity string         `json:"integrity,omitempty"`
	Current   string         `json:"current,omitempty"`
}

// Search only on demand. Match local text but never return raw excerpts or
// infer a Git dependency. A caller must distinguish a saved edition from a
// legacy handover and today's mutable working copy.
func findResearch(w *workspace, q researchQuery) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	if q.ID != "" && valid(q.ID) != nil || q.Limit < 0 {
		return nil, errors.New("请核对调研任务编号和结果条数")
	}
	found := &researchSearch{w: w, query: q, hits: []researchHit{}, warnings: []string{}}
	if q.ID != "" {
		t, err := w.task(q.ID)
		if err != nil {
			return nil, err
		}
		found.task(t)
	} else {
		// Unlike a mutation, lookup can still show the other topics when
		// one old record is damaged. Never hide that the result is partial.
		for _, dir := range found.entries(meta + "/tasks") {
			if !dir.IsDir() {
				continue
			}
			t, err := w.task(dir.Name())
			if err != nil {
				found.warnings = append(found.warnings, "已跳过无法核实的任务记录")
				continue
			}
			found.task(t)
		}
		found.currentDocs()
	}
	// Keep every same-name candidate, placing completed editions first.
	slices.SortStableFunc(found.hits, func(a, b researchHit) int {
		if a.Source != b.Source {
			order := []string{"edition", "legacy", "active", "current"}
			return slices.Index(order, a.Source) - slices.Index(order, b.Source)
		}
		return strings.Compare(b.Updated, a.Updated)
	})
	total := len(found.hits)
	if q.Limit > 0 && total > q.Limit {
		found.hits = found.hits[:q.Limit]
	}
	return Object{"total": total, "items": found.hits, "warnings": found.warnings}, nil
}

type researchSearch struct {
	w        *workspace
	query    researchQuery
	hits     []researchHit
	warnings []string
}

func (s *researchSearch) matches(h researchHit, text string) bool {
	corpus := strings.ToLower(strings.Join([]string{h.ID, h.Title, h.Topic, h.Path, h.Summary, text}, "\n"))
	for _, term := range strings.FieldsFunc(strings.ToLower(s.query.Query), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",，、", r)
	}) {
		if !strings.Contains(corpus, term) {
			return false
		}
	}
	return true
}

// An untrusted source may be a symlink, a device or a very large file.
// Index only safe Markdown and leave the full original for explicit review.
func (s *researchSearch) text(name string) (string, bool) {
	p, err := s.w.path(name)
	if err == nil && safeText(name) == nil {
		if info, e := os.Lstat(p); e == nil && info.Mode().IsRegular() && info.Size() <= 8<<20 {
			if b, e := os.ReadFile(p); e == nil && utf8.Valid(b) && safeText(string(b)) == nil {
				return string(b), true
			}
		}
	}
	s.warnings = append(s.warnings, "已跳过不可读、过大或需脱敏的调研材料")
	return "", false
}

func (s *researchSearch) task(t task) {
	if len(t.Repos) != 0 || t.State == "creating" || t.State == "closing" || safeText(t.ID, t.Title, t.Summary, t.ResearchTopic) != nil {
		return
	}
	h := researchHit{ID: t.ID, Title: t.Title, Topic: t.ResearchTopic, State: t.State, Updated: t.Updated, Summary: t.Summary,
		Source: "active", Path: meta + "/tasks/" + t.ID + "/requirements.md"}
	body, _ := s.text(h.Path)
	if t.State == "closed" {
		h.Source = "legacy"
		note, ok := s.finished(&h)
		if !ok {
			return
		}
		body += "\n" + note
	}
	// An old non-code record is not necessarily research. Do not attach
	// a similarly named current folder to an unversioned handover.
	if h.Topic == "" && !strings.Contains(body, "docs/research/") && !strings.Contains(t.Title+body, "调研") && !strings.Contains(strings.ToLower(t.Title+body), "research") {
		return
	}
	if !s.matches(h, body) {
		// Content search reads only the saved Markdown, never a newer draft.
		for _, f := range h.Files {
			if strings.HasSuffix(f.Snapshot, ".md") {
				if b, ok := s.text(f.Snapshot); ok && digest([]byte(b)) == f.Hash {
					body += "\n" + b
				}
			}
		}
		if !s.matches(h, body) {
			return
		}
	}
	s.hits = append(s.hits, h)
}

func (s *researchSearch) finished(h *researchHit) (string, bool) {
	var doc finishDocument
	if err := optional(s.w.read(finishNote(h.ID), &doc)); err != nil {
		s.warnings = append(s.warnings, h.ID+" 的交接记录不可读取")
		return "", false
	}
	if doc.Path == "" {
		return "", true
	}
	if !strings.HasPrefix(doc.Path, "handovers/tasks/"+h.ID+"/finish/") {
		s.warnings = append(s.warnings, h.ID+" 的交接路径不匹配")
		return "", false
	}
	h.Path = meta + "/" + doc.Path
	note, ok := s.text(h.Path)
	if !ok || digest([]byte(note)) != doc.Hash {
		s.warnings = append(s.warnings, h.ID+" 的交接原件丢失或已修改")
		return "", false
	}
	v := doc.Research
	if v == nil {
		return note, true
	}
	if !strings.Contains(note, v.marker()) || !v.valid() {
		s.warnings = append(s.warnings, h.ID+" 的完结版本清单不符")
		return "", false
	}
	h.Source, h.Topic, h.Files, h.Integrity = "edition", v.Topic, v.Files, "unchecked"
	// A targeted lookup verifies every selected file. A name lookup should
	// not force all experiments through another checksum pass.
	if s.query.ID != "" {
		if err := s.w.verifyResearchFiles(v); err != nil {
			s.warnings = append(s.warnings, h.ID+" 的完结快照已变化或缺失")
			h.Integrity = "changed_or_missing"
		} else {
			h.Integrity = "verified"
			h.Current = "same"
			if s.w.checkResearchSources(v) != nil {
				h.Current = "changed_or_missing"
			} else if len(v.Files) == 0 {
				h.Current = "handover_only"
			}
		}
	}
	return note, true
}

// Older projects may have documents but no task, ticket or catalog at all.
func (s *researchSearch) currentDocs() {
	for _, name := range []string{"调研.md", "技术可行性验证.md", "技术验证.md"} {
		if exists(filepath.Join(s.w.Root, name)) {
			s.currentDoc(name, strings.TrimSuffix(name, ".md"))
		}
	}
	const base = "docs/research"
	for _, entry := range s.entries(base) {
		name := entry.Name()
		if entry.IsDir() {
			for _, file := range s.entries(base + "/" + name) {
				if !file.IsDir() {
					s.currentDoc(base+"/"+name+"/"+file.Name(), name)
				}
			}
		} else {
			s.currentDoc(base+"/"+name, strings.TrimSuffix(name, filepath.Ext(name)))
		}
	}
}

func (s *researchSearch) entries(dir string) []os.DirEntry {
	p, e := s.w.path(dir)
	if e == nil && (dir == meta+"/tasks" || !protected(dir)) {
		info, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil && info.IsDir() {
			if items, err := os.ReadDir(p); err == nil {
				return items
			}
		}
	}
	s.warnings = append(s.warnings, "已跳过有路径冲突或无法安全读取的调研目录")
	return nil
}

func (s *researchSearch) currentDoc(name, topic string) {
	if protected(name) || !strings.EqualFold(filepath.Ext(name), ".md") {
		return
	}
	h := researchHit{Path: name, Topic: topic, Source: "current"}
	if body, ok := s.text(name); ok && s.matches(h, body) {
		s.hits = append(s.hits, h)
	}
}
