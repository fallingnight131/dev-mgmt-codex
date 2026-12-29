package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type handoverNote struct {
	Files         []string `json:"files,omitempty" yaml:"files,omitempty"`
	ResearchTopic string   `json:"research_topic,omitempty" yaml:"research_topic,omitempty"`
	Applicability string   `json:"applicability,omitempty" yaml:"applicability,omitempty"`
	Progress      string   `json:"progress"`
	Decisions     string   `json:"decisions"`
	Open          string   `json:"open"`
	Next          string   `json:"next"`
	Review        string   `json:"memory_review"`
	References    []string `json:"references"`
	Gaps          string   `json:"gaps"`
}
type prepareArgs struct {
	rotationRef
	From     string       `json:"from"`
	Mode     string       `json:"mode"`
	Title    string       `json:"title"`
	Last     string       `json:"last_turn"`
	Stopped  bool         `json:"stopped"`
	Evidence string       `json:"evidence"`
	Archive  bool         `json:"archive"`
	Note     handoverNote `json:"note"`
}

func allPresent(values ...string) bool {
	for _, v := range values {
		if strings.TrimSpace(v) == "" {
			return false
		}
	}
	return true
}

func (r *rotation) noteDir() string {
	if r.Source.Task != "" {
		return "handovers/tasks/" + r.Source.Task + "/" + r.Source.Role
	}
	return "handovers/" + r.Source.Role
}

func (w *workspace) writeHandover(r *rotation, n handoverNote, scene rotationScene) error {
	var text strings.Builder
	if r.Source.Role == "result" {
		fmt.Fprintf(&text, "# %s · 任务 %s 阶段成果\n\n", r.Title, r.Source.Task)
	} else {
		fmt.Fprintf(&text, "# %s · 会话交接\n\n职责 %s · 任务 %s · 记忆版本 %d\n\n", r.Title, r.Source.Role, r.Source.Task, scene.Memory)
	}
	text.WriteString("仅供核实工作现场，旧会话的操作授权不转移。stale 和 pending 记录必须重新核实。\n")
	for _, section := range [][2]string{
		{"当前进度", n.Progress}, {"已确认的决定", n.Decisions}, {"适用条件与限制", n.Applicability}, {"未决事项", n.Open}, {"下一步", n.Next},
		{"记忆维护", n.Review}, {"需补充核实", n.Gaps}, {"工作树", strings.Join(scene.Trees, "\n")},
		{"项目图册与原图版本", strings.Join(scene.Figures, "\n")}, {"记忆索引与修订", strings.Join(scene.Facts, "\n")}, {"相关资料", strings.Join(n.References, "\n")},
	} {
		if section[1] != "" {
			fmt.Fprintf(&text, "\n## %s\n\n%s\n", section[0], section[1])
		}
	}
	body := text.String()
	if len(body) > 256<<10 || safeText(body) != nil {
		return errors.New("请精简并脱敏交接记录")
	}
	dir, e := w.db(r.noteDir())
	if e != nil {
		return e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	next := 1
	for _, x := range entries {
		if strings.HasSuffix(x.Name(), ".md") {
			if i, err := strconv.Atoi(strings.TrimSuffix(x.Name(), ".md")); err == nil && i < 1_000_000_000 {
				next = max(next, i+1)
			}
		}
	}
	r.Note = fmt.Sprintf("%s/%04d.md", r.noteDir(), next)
	r.Hash = digest([]byte(body))
	path, e := w.db(r.Note)
	if e != nil {
		return e
	}
	// Publish only after fsync. No existing, user-edited or concurrent note
	// may be overwritten. An orphan after a power cut is left available.
	file, e := os.CreateTemp(dir, ".handover-*")
	if e != nil {
		return e
	}
	defer os.Remove(file.Name())
	if _, e = file.WriteString(body); e == nil {
		e = file.Sync()
	}
	if e = errors.Join(e, file.Close()); e != nil {
		return e
	}
	return publishHandover(file.Name(), path)
}

func publishHandover(tmp, path string) error {
	err := renameNew(tmp, path)
	// Some WSL mounts reject RENAME_NOREPLACE. A hard link to the synced
	// sibling also publishes atomically and can never replace an existing
	// note. The caller removes the temporary name in either case.
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		return os.Link(tmp, path)
	}
	return err
}

func prepareRotation(w *workspace, a prepareArgs) (any, error) {
	if e := approval(a.Confirm); e != nil {
		return nil, e
	}
	if a.From == "" {
		a.From = w.Actor
	}
	if !a.Stopped || !allPresent(a.Title, a.Evidence, a.Note.Progress, a.Note.Next, a.Note.Decisions, a.Note.Open, a.Note.Review) || valid(a.From, w.Actor) != nil || safeObject(a) != nil {
		return nil, errors.New("请先确认停止写入，提供脱敏的标题、现场依据、进度、决定、未决事项、记忆复核与下一步")
	}
	if !slices.Contains([]string{"normal", "recovery"}, a.Mode) || a.Mode == "recovery" && !allPresent(a.Note.Gaps) ||
		(a.Last == "" && (a.Mode != "recovery" || a.Archive)) || a.Last != "" && valid(a.Last) != nil {
		return nil, errors.New("需要交接模式与最后核对轮次，异常交接注明缺失项，历史不可读时保留原会话")
	}
	if a.Archive && !w.Config.Rotation.Archive {
		return nil, errors.New("配置要求保留原会话")
	}
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return nil, e
	}
	x := s.find(a.From)
	if x.ID == "" || x.Task != "" && valid(x.Task) != nil || !slices.Contains([]string{"primary", "operations", "development", "research", "review", "troubleshooting"}, x.Role) {
		return nil, errors.New("请先核实原会话绑定与任务")
	}
	b, e := w.rotations()
	if e != nil {
		return nil, e
	}
	// A new, unbound primary may reconstruct the project only when the old
	// primary is unavailable and the user explicitly authorized recovery.
	rescue := x.ID == s.Primary.ID && a.Mode == "recovery" && s.find(w.Actor).ID == "" && !b.retired(w.Actor)
	r := &rotation{ID: token(), Source: x, Stage: "prepared", Title: a.Title, Mode: a.Mode, Archive: a.Archive}
	if a.ID == "" {
		if w.Actor != x.ID && w.Actor != s.Primary.ID && !rescue {
			return nil, errors.New("只能交接自身职责或由主会话协调")
		}
		if b.involves(x.ID) || rescue && b.involves(w.Actor) || a.Revision != 0 {
			return nil, errors.New("存在轮换记录，请先用 rotation show 核对进度")
		}
		if rescue {
			r.Next = w.Actor
			r.Stage = "assigned"
			r.Created = a.Evidence
		}
	} else {
		r = b[a.ID]
		if r == nil || !r.transferable() || r.Revision != a.Revision || fingerprint(x) != fingerprint(r.Source) || (a.Archive && !r.Archive) || (r.Mode != a.Mode && a.Mode != "recovery") {
			return nil, errors.New("交接范围或版本已变化，请重新核对")
		}
		if w.Actor != x.ID && w.Actor != s.Primary.ID && w.Actor != r.Next {
			if !rescue || r.Stage != "prepared" || b.involves(w.Actor) {
				return nil, errors.New("禁止替换已指派的接管者")
			}
			r.Next, r.Stage, r.Created = w.Actor, "assigned", a.Evidence
		}
		r.Mode, r.Archive = a.Mode, a.Archive
	}
	scene, e := w.rotationScene(x)
	if e != nil {
		return nil, e
	}
	if scene.PictureGaps && a.Archive {
		return nil, errors.New("图片尚未核实，先检查 figure inbox 和原件，或保留旧会话交接")
	}
	r.Title, r.Last, r.Snapshot, r.Memory = a.Title, a.Last, scene.Digest, scene.Memory
	r.Prepared = a.Evidence
	r.Owned, r.Experiments = scene.Owned, scene.Experiments
	if e = w.writeHandover(r, a.Note, scene); e != nil {
		return nil, e
	}
	result, err := b.save(w, r)
	if err == nil {
		r.Audit = w.auditSummary(x.Task)
	}
	return result, err
}

type assignArgs struct {
	rotationRef
	Next    string `json:"next"`
	Receipt string `json:"receipt"`
}

func assignRotation(w *workspace, a assignArgs) (any, error) {
	b, r, s, e := w.rotationFor(a.rotationRef)
	if e != nil {
		return nil, e
	}
	if r.Stage != "prepared" || valid(a.Next) != nil || s.find(a.Next).ID != "" || b.involves(a.Next) || b.retired(a.Next) || !allPresent(a.Receipt) || safeObject(a) != nil {
		return nil, errors.New("请核实新建的空白会话 ID 与创建回执，已有负责人时禁止重复指派")
	}
	r.Next, r.Created, r.Stage = a.Next, a.Receipt, "assigned"
	return b.save(w, r)
}

func (w *workspace) verifyNote(r *rotation) error {
	if filepath.ToSlash(filepath.Dir(r.Note)) != r.noteDir() {
		return errors.New("交接文档路径不匹配")
	}
	p, e := w.db(r.Note)
	if e != nil {
		return e
	}
	if hash, e := sumFile(p); e != nil || hash != r.Hash {
		return errors.New("交接文档缺失或已变化，请核对后重新准备")
	}
	return nil
}
