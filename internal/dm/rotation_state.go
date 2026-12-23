package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const rotationDir = "state/session-rotations/"
const rotationsFile = rotationDir + "index.yaml"

// One authoritative row per handoff, retained after archival for tracing.
// Only hashes, scope and receipts go here. The human-readable notes are
// immutable, and a refresh creates a new numbered document.
type rotation struct {
	Audit        *auditReport `json:"audit,omitempty" yaml:"-"`
	ID           string       `json:"id"`
	Revision     int          `json:"revision"`
	Stage        string       `json:"stage"`
	Mode         string       `json:"mode"`
	Source       session      `json:"source"`
	Next         string       `json:"next,omitempty"`
	Last         string       `json:"last_turn" yaml:"last_turn"`
	Archive      bool         `json:"archive"`
	Prepared     string       `json:"preparation_evidence" yaml:"preparation_evidence"`
	Supplements  []string     `json:"supplements,omitempty"`
	Note         string       `json:"note"`
	Hash         string       `json:"note_hash" yaml:"note_hash"`
	Snapshot     string       `json:"snapshot"`
	Memory       int          `json:"memory_version" yaml:"memory_version"`
	Owned        []string     `json:"owned,omitempty"`
	Experiments  []experiment `json:"experiments,omitempty"`
	Title        string       `json:"title"`
	Created      string       `json:"creation_receipt,omitempty" yaml:"creation_receipt,omitempty"`
	Evidence     string       `json:"takeover_receipt,omitempty" yaml:"takeover_receipt,omitempty"`
	ArchiveCheck string       `json:"archive_check,omitempty" yaml:"archive_check,omitempty"`
	Receipt      string       `json:"archive_receipt,omitempty" yaml:"archive_receipt,omitempty"`
	Updated      string       `json:"updated"`
}

func (r *rotation) transferable() bool { return r.Stage == "prepared" || r.Stage == "assigned" }
func (r *rotation) finished() bool {
	return r.Stage == "cancelled" || r.Stage == "retained" || r.Stage == "archived"
}

type rotationBook map[string]*rotation

func (w *workspace) rotations() (rotationBook, error) {
	var b rotationBook
	if e := optional(w.read(rotationsFile, &b)); e != nil {
		return nil, e
	}
	if b == nil {
		b = rotationBook{}
	}
	for id, r := range b {
		if r == nil || id != r.ID || valid(id, r.Source.ID) != nil || r.Revision < 1 || (!r.finished() && !r.transferable() && !slices.Contains([]string{"switching", "accepted", "archive_ready"}, r.Stage)) || r.Next == r.Source.ID || (r.Stage != "prepared" && r.Stage != "cancelled" && valid(r.Next) != nil) {
			return nil, errors.New("会话轮换记录异常，请核对交接状态")
		}
	}
	return b, nil
}

func (b rotationBook) frozen(id string) bool {
	for _, r := range b {
		if id != "" && (r.Source.ID == id || r.Next == id) && (r.transferable() || r.Stage == "switching") {
			return true
		}
	}
	return false
}
func (b rotationBook) involves(id string) bool {
	for _, r := range b {
		if id != "" && (r.Source.ID == id || r.Next == id) && !r.finished() {
			return true
		}
	}
	return false
}

// A previously retired writer cannot be a new blank successor. A cancelled
// assignment, on the other hand, never acquired the role.
func (b rotationBook) retired(id string) bool {
	for _, r := range b {
		if r.Source.ID == id && r.transferred() {
			return true
		}
	}
	return false
}
func (r *rotation) transferred() bool {
	return r.Stage == "accepted" || r.Stage == "archive_ready" || r.Stage == "archived" || r.Stage == "retained"
}

func (b rotationBook) save(w *workspace, r *rotation) (any, error) {
	r.Revision++
	r.Updated = now()
	b[r.ID] = r
	return r, w.save(rotationsFile, b)
}

func (w *workspace) rotationStatus(out Object) error {
	b, e := w.rotations()
	if e != nil {
		return e
	}
	var s sessions
	if e = w.read(sessionsFile, &s); e != nil {
		return e
	}
	u, e := w.usage()
	if e != nil {
		return e
	}
	pending := []*rotation{}
	var interrupted Object
	for _, id := range keys(b) {
		r := b[id]
		// If a primary dies after preparing but before assigning, expose
		// only the transaction reference for an explicit rescue.
		if r.Stage == "prepared" && r.Source.ID == s.Primary.ID && w.Actor != "" && s.find(w.Actor).ID == "" {
			interrupted = Object{"id": r.ID, "revision": r.Revision}
		}
		if !r.finished() && w.Actor != "" && (w.Actor == s.Primary.ID || w.Actor == r.Source.ID || w.Actor == r.Next) {
			pending = append(pending, b[id])
		}
	}
	suggestions := []Object{}
	for _, x := range append([]session{s.Primary, s.Operations}, s.Others...) {
		if x.ID != "" && (w.Actor == s.Primary.ID || w.Actor == x.ID) {
			blocked := ""
			if b.involves(x.ID) {
				blocked = "rotation"
			} else if a, ok := out["acceptance"].(Object); ok && a["active"] != nil {
				blocked = "acceptance"
			}
			suggestions = append(suggestions, w.Config.Rotation.advice(x, u[x.ID], rotationCheck{}, blocked))
		}
	}
	out["rotation"] = Object{"pending": pending, "sessions": suggestions, "recoverable_primary": interrupted,
		"enabled": w.Config.Rotation.Enabled, "metrics": w.Config.Rotation.Metrics}
	out["operations_route"] = b.opsRoute(s, w.Actor)
	return nil
}

// Safety checks for a suggested handover can invoke Git for every owned
// tree. Recheck the assignment after releasing the status snapshot lock.
func (w *workspace) checkStatusPrompts(out Object) {
	for _, item := range out["rotation"].(Object)["sessions"].([]Object) {
		if item["prompt"] != true {
			continue
		}
		x, e := w.managedSession(item["session"].(string))
		if e == nil {
			e = w.promptSafety(x)
		}
		if e != nil {
			item["blocked_by"], item["prompt"] = e.Error(), false
		}
	}
}

// The workspace lock serializes commands. During a multi-file cutover only
// recovery may write. In the longer human review phase freeze the two
// participants, not the other active tasks. No text instruction grants access.
func (w *workspace) guardRotation(name string) error {
	if name == "status" || name == "rotation show" || name == "rotation recover" {
		return nil
	}
	b, e := w.rotations()
	if e != nil {
		return e
	}
	for _, r := range b {
		if r.Stage == "switching" {
			return fmt.Errorf("ROTATION_RECOVERY_REQUIRED 请先用 rotation recover 续办 %s", r.ID)
		}
	}
	if strings.HasPrefix(name, "rotation ") || name == "task show" || name == "ops route" || name == "status brief" {
		return nil
	}
	if b.frozen(w.Actor) {
		return errors.New("ROTATION_READ_ONLY 会话交接期间只读，请先接管或取消轮换")
	}
	// Legacy reassignment paths must not acquire a pending writer or transfer
	// away the coordinator while a cutover is being verified.
	if slices.Contains([]string{"session transfer", "session bind", "task handoff", "task close", "task archived", "init apply", "init recover", "init runtime"}, name) {
		for _, r := range b {
			if r.transferable() {
				return errors.New("ROTATION_PENDING 交接期间请勿重复改绑、回收任务或重新初始化")
			}
		}
	}
	return nil
}

type rotationRef struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Confirm  bool   `json:"confirm"`
}

func (w *workspace) rotationFor(a rotationRef) (rotationBook, *rotation, sessions, error) {
	var s sessions
	if e := approval(a.Confirm); e != nil {
		return nil, nil, s, e
	}
	b, e := w.rotations()
	if e != nil {
		return nil, nil, s, e
	}
	r := b[a.ID]
	if r == nil {
		return nil, nil, s, errors.New("未找到轮换记录")
	}
	if e = stale(a.Revision, r.Revision); e != nil {
		return nil, nil, s, e
	}
	if e = w.read(sessionsFile, &s); e != nil {
		return nil, nil, s, e
	}
	if w.Actor == "" || w.Actor != s.Primary.ID && w.Actor != r.Source.ID && w.Actor != r.Next {
		return nil, nil, s, errors.New("仅交接双方或主会话可处理本次轮换")
	}
	return b, r, s, nil
}

func showRotation(w *workspace, a byID) (any, error) {
	b, e := w.rotations()
	if e != nil {
		return nil, e
	}
	var s sessions
	if e = w.read(sessionsFile, &s); e != nil {
		return nil, e
	}
	visible := func(r *rotation) bool {
		return w.Actor != "" && (w.Actor == s.Primary.ID || w.Actor == r.Source.ID || w.Actor == r.Next)
	}
	if a.ID == "" {
		rows := []*rotation{}
		for _, id := range keys(b) {
			if visible(b[id]) {
				rows = append(rows, b[id])
			}
		}
		return Object{"rotations": rows}, nil
	}
	r := b[a.ID]
	if r == nil || !visible(r) {
		return nil, errors.New("未找到当前会话可读的轮换记录")
	}
	return Object{"rotation": r, "document": meta + "/" + r.Note, "read_only": b.frozen(w.Actor)}, nil
}

func cancelRotation(w *workspace, a rotationRef) (any, error) {
	b, r, s, e := w.rotationFor(a)
	if e != nil {
		return nil, e
	}
	if !r.transferable() || w.Actor != r.Source.ID && w.Actor != s.Primary.ID || s.find(r.Source.ID).ID == "" {
		return nil, errors.New("仅原会话或主会话可在切换前取消，保留现场和交接文档")
	}
	r.Stage = "cancelled"
	return b.save(w, r)
}
