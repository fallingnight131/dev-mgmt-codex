package dm

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

const memoryFile = "memory/index.yaml"

type fact struct {
	ID         string   `json:"id"`
	Topic      string   `json:"topic"`
	Kind       string   `json:"kind"`
	Scope      string   `json:"scope"`
	Text       string   `json:"text"`
	Source     string   `json:"source"`
	Evidence   string   `json:"evidence,omitempty"`
	Conditions string   `json:"conditions,omitempty"`
	Files      []string `json:"files,omitempty"`
	References []string `json:"references,omitempty"`
}
type memory struct {
	Fact      fact              `json:"fact"`
	Revision  int               `json:"revision"`
	State     string            `json:"state"`
	Version   int               `json:"version"`
	At        string            `json:"at"`
	By        string            `json:"by"`
	Reason    string            `json:"reason,omitempty"`
	Checksums map[string]string `json:"checksums,omitempty"`
	BasedOn   map[string]int    `json:"based_on,omitempty" yaml:"based_on,omitempty"`
}
type memoryIndex struct {
	Version int               `json:"version"`
	Records map[string]memory `json:"records"`
	Changes []change          `json:"changes"`
}
type change struct {
	Version  int    `json:"version"`
	ID       string `json:"id"`
	Scope    string `json:"scope"`
	State    string `json:"state"`
	Revision int    `json:"revision"`
}
type rememberArgs struct {
	Fact     fact   `json:"fact"`
	Revision int    `json:"revision"`
	State    string `json:"state"`
	Reason   string `json:"reason"`
	Confirm  bool   `json:"confirm"`
}

func (w *workspace) memoryIndex() (memoryIndex, error) {
	m := memoryIndex{Records: map[string]memory{}}
	e := optional(w.read(memoryFile, &m))
	if e != nil {
		return m, e
	}
	if m.Records == nil {
		m.Records = map[string]memory{}
	}
	for id, x := range m.Records {
		if id != x.Fact.ID || valid(id) != nil || x.Revision < 1 || x.Version > m.Version {
			return m, errors.New("记忆索引异常")
		}
	}
	return m, w.reconcileMemory(m)
}
func (m memory) path() string {
	folder := "pending"
	switch m.State {
	case "active":
		folder = "current"
	case "superseded", "revoked", "archived":
		return fmt.Sprintf("memory/history/%s/%06d.yaml", m.Fact.ID, m.Revision)
	}
	return "memory/" + folder + "/" + m.Fact.ID + ".yaml"
}
func (m *memoryIndex) update(w *workspace, x memory) error {
	old, exists := m.Records[x.Fact.ID]
	x.Version = m.Version + 1
	x.Revision = old.Revision + 1
	x.By = w.Actor
	x.At = now()
	changeSet := memoryWrite{After: x}
	if exists {
		changeSet.Before = &old
		if err := w.memoryView(old.path(), &old, &old); err != nil {
			return err
		}
	}
	if !exists || old.path() != x.path() {
		if err := w.memoryView(x.path(), nil, nil); err != nil {
			return err
		}
	}
	if err := w.save(memoryWriteFile, changeSet); err != nil {
		return err
	}
	var prior *memory
	if exists && old.path() == x.path() {
		prior = &old
	}
	if err := w.memoryView(x.path(), prior, &x); err != nil {
		return errors.Join(err, w.reconcileMemory(*m))
	}
	next := memoryIndex{
		Version: x.Version,
		Records: maps.Clone(m.Records),
		Changes: append(slices.Clone(m.Changes), change{x.Version, x.Fact.ID, x.Fact.Scope, x.State, x.Revision}),
	}
	next.Records[x.Fact.ID] = x
	if err := w.save(memoryFile, next); err != nil {
		return errors.Join(err, w.reconcileMemory(*m))
	}
	*m = next
	return w.reconcileMemory(next)
}
func (w *workspace) fileEvidence(name string) (string, error) {
	if protected(name) {
		return "", errors.New("不应对本地秘密或管理文件建立记忆依赖")
	}
	p, e := w.path(name)
	if e != nil {
		return "", e
	}
	st, e := os.Stat(p)
	if e != nil || !st.Mode().IsRegular() {
		return "", errors.New("记忆依据文件不可读取")
	}
	return sumFile(p)
}
func (m *memoryIndex) recheck(w *workspace) error {
	// A factual conclusion can be invalidated by its evidence; a user rule
	// never expires simply because the code currently disagrees with it.
	for dirty := true; dirty; {
		dirty = false
		for _, id := range keys(m.Records) {
			x := m.Records[id]
			if x.State != "active" || x.Fact.Kind == "decision" {
				continue
			}
			why := ""
			for file, hash := range x.Checksums {
				if sha, e := w.fileEvidence(file); e != nil || sha != hash {
					why = "依据文件已变更或缺失 " + file
					break
				}
			}
			for ref, rev := range x.BasedOn {
				latest := m.Records[ref]
				if latest.State != "active" || latest.Revision != rev {
					why = "引用记录已变更 " + ref
					break
				}
			}
			if why != "" {
				x.State = "stale"
				x.Reason = why
				if e := m.update(w, x); e != nil {
					return e
				}
				dirty = true
			}
		}
	}
	return nil
}
func member(w *workspace) error {
	return w.require("primary", "development", "operations", "research", "review", "troubleshooting")
}
func (w *workspace) memoryScope(scope string) error {
	if scope == "project" {
		return nil
	}
	kind, id, ok := strings.Cut(scope, "/")
	if !ok || valid(id) != nil {
		return errors.New("需给出 project、task/<id>、repo/<id> 或 module/<id> 适用范围")
	}
	switch kind {
	case "task":
		t, e := w.task(id)
		if e != nil {
			return e
		}
		return w.taskRole(t, "primary", "operations", "review", "research", "troubleshooting")
	case "repo":
		_, _, e := w.repo(id)
		return e
	case "module":
		return nil
	}
	return errors.New("未知适用范围")
}
func remember(w *workspace, in rememberArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	f := in.Fact
	if e := valid(f.ID); e != nil {
		return nil, e
	}
	idx, e := w.memoryIndex()
	if e != nil {
		return nil, e
	}
	if e = idx.recheck(w); e != nil {
		return nil, e
	}
	old, exists := idx.Records[f.ID]
	if e = stale(in.Revision, old.Revision); e != nil {
		return nil, e
	}
	if in.State == "" {
		in.State = "pending"
	}
	if !slices.Contains([]string{"pending", "active", "stale", "archived", "revoked"}, in.State) {
		return nil, errors.New("记忆状态无效")
	}
	if exists && f.Text == "" {
		f = old.Fact
	}
	if f.Topic == "" || f.Text == "" || f.Source == "" || !slices.Contains([]string{"decision", "technical", "experience", "progress", "reference"}, f.Kind) {
		return nil, errors.New("记忆需注明主题、内容、类型、范围与来源")
	}
	if e = w.memoryScope(f.Scope); e != nil {
		return nil, e
	}
	if e = safeObject(in); e != nil {
		return nil, e
	}
	if exists && (old.Fact.Scope != f.Scope || old.Fact.Topic != f.Topic || old.Fact.Kind != f.Kind) {
		return nil, errors.New("更改类型、主题或范围需另建记录并明确替换关系")
	}
	if exists && old.State == in.State && fingerprint(old.Fact) == fingerprint(f) {
		return old, nil
	}
	if exists && in.Reason == "" && old.State == in.State && f.Kind != "decision" && f.Evidence != "" && f.Evidence != old.Fact.Evidence {
		in.Reason = "验证依据更新"
	}
	if exists && in.Reason == "" {
		return nil, errors.New("请提供修订原因")
	}
	if f.Kind == "decision" && (in.State == "active" || exists && old.State == "active" || in.State == "revoked") {
		if e = approval(in.Confirm); e != nil {
			return nil, e
		}
	}
	x := memory{Fact: f, Reason: in.Reason, State: in.State}
	if in.State == "active" {
		if f.Kind != "decision" && f.Evidence == "" {
			return nil, errors.New("生效前需提供验证依据")
		}
		for id, prior := range idx.Records {
			if id != f.ID && prior.State == "active" && prior.Fact.Scope == f.Scope && strings.EqualFold(prior.Fact.Topic, f.Topic) {
				return nil, fmt.Errorf("该主题已有有效记录 %s，请核对后修订", id)
			}
		}
		x.Checksums = map[string]string{}
		x.BasedOn = map[string]int{}
		for _, name := range f.Files {
			h, e := w.fileEvidence(name)
			if e != nil {
				return nil, e
			}
			x.Checksums[name] = h
		}
		for _, id := range f.References {
			ref := idx.Records[id]
			if id == f.ID || ref.State != "active" {
				return nil, errors.New("不能引用自身或非生效记录")
			}
			x.BasedOn[id] = ref.Revision
		}
	}
	if e = idx.update(w, x); e != nil {
		return nil, e
	}
	if e = idx.recheck(w); e != nil {
		return nil, e
	}
	return idx.Records[f.ID], nil
}

type cursor struct {
	Version int      `json:"version"`
	Scopes  []string `json:"scopes"`
}
type readMemoryArgs struct {
	Scopes []string `json:"scopes"`
	State  string   `json:"state"`
	Full   bool     `json:"full"`
}

func recall(w *workspace, in readMemoryArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	idx, e := w.memoryIndex()
	if e != nil {
		return nil, e
	}
	if e = idx.recheck(w); e != nil {
		return nil, e
	}
	var last cursor
	if e = optional(w.read("local/cursors/"+w.Actor+".yaml", &last)); e != nil {
		return nil, e
	}
	scopes := slices.Clone(in.Scopes)
	if !slices.Contains(scopes, "project") {
		scopes = append(scopes, "project")
	}
	slices.Sort(scopes)
	scopes = slices.Compact(scopes)
	state := in.State
	if state == "" {
		state = "active"
	}
	full := in.Full || state != "active" || !slices.Equal(scopes, last.Scopes) || last.Version > idx.Version || len(idx.Changes) != idx.Version
	from := last.Version
	if full {
		from = 0
	}
	items := []memory{}
	changes := []change{}
	for _, id := range keys(idx.Records) {
		x := idx.Records[id]
		if x.Version > from && x.State == state && slices.Contains(scopes, x.Fact.Scope) {
			items = append(items, x)
		}
	}
	for _, c := range idx.Changes {
		if c.Version > from && slices.Contains(scopes, c.Scope) {
			changes = append(changes, c)
		}
	}
	return Object{"full": full, "cursor": cursor{idx.Version, scopes}, "items": items, "changes": changes}, nil
}
func ackMemory(w *workspace, c cursor) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	x, e := w.memoryIndex()
	if e != nil {
		return nil, e
	}
	if c.Version < 0 || c.Version > x.Version || !slices.Contains(c.Scopes, "project") {
		return nil, errors.New("无效的同步位置")
	}
	var prev cursor
	name := "local/cursors/" + w.Actor + ".yaml"
	if e = optional(w.read(name, &prev)); e != nil {
		return nil, e
	}
	if c.Version < prev.Version {
		return nil, errors.New("已处理更新版本")
	}
	if c.Version == prev.Version && slices.Equal(c.Scopes, prev.Scopes) {
		return prev, nil
	}
	return c, w.save(name, c)
}
