package dm

import (
	"errors"
	"path/filepath"
	"slices"
)

type rotationAttachment struct {
	Path    string `json:"path"`
	Managed *bool  `json:"managed"`
}

type acceptArgs struct {
	rotationRef
	Last     string               `json:"last_turn"`
	Hash     string               `json:"note_hash"`
	Title    string               `json:"title"`
	Evidence string               `json:"evidence"`
	Stopped  bool                 `json:"stopped"`
	Trees    []rotationAttachment `json:"trees"`
}

func (w *workspace) verifyAttachments(expected []string, actual []rotationAttachment) error {
	if len(actual) != len(expected) {
		return errors.New("请先在新会话挂接原有的全部工作树")
	}
	found := map[string]bool{}
	for _, a := range actual {
		if a.Managed == nil || *a.Managed || !filepath.IsAbs(a.Path) {
			return errors.New("请提供非托管工作树的真实绝对路径回执")
		}
		var match string
		for _, rel := range expected {
			if samePath(filepath.Join(w.Root, rel), a.Path) {
				match = rel
				break
			}
		}
		if match == "" || found[match] {
			return errors.New("挂接路径不匹配或重复")
		}
		found[match] = true
	}
	return nil
}

func acceptRotation(w *workspace, a acceptArgs) (any, error) {
	b, r, s, e := w.rotationFor(a.rotationRef)
	if e != nil {
		return nil, e
	}
	if r.Stage != "assigned" || w.Actor != r.Next || s.find(r.Next).ID != "" || !a.Stopped || !allPresent(a.Evidence) || safeObject(a) != nil ||
		a.Last != r.Last || a.Title != r.Title || a.Hash != r.Hash || fingerprint(s.find(r.Source.ID)) != fingerprint(r.Source) {
		return nil, errors.New("请由新会话复核标题、最后轮次、旧写入者退出、交接文档和实际现场，变化后刷新交接")
	}
	if e = w.verifyNote(r); e != nil {
		return nil, e
	}
	scene, e := w.rotationScene(r.Source)
	if e != nil {
		return nil, e
	}
	if scene.Digest != r.Snapshot || !slices.Equal(r.Owned, scene.Owned) || !slices.Equal(r.Experiments, scene.Experiments) {
		return nil, errors.New("STALE_HANDOVER 任务、代码、记忆、图册或运行状态已变化，保留两端，请更新交接记录")
	}
	if e = w.verifyAttachments(scene.Trees, a.Trees); e != nil {
		return nil, e
	}
	// The acceptance is durable before editing any owner. All subsequent
	// replacements are idempotent, and the session binding is written last.
	r.Stage, r.Evidence = "switching", a.Evidence
	if _, e = b.save(w, r); e != nil {
		return nil, e
	}
	return w.finishSwitch(b, r, s)
}

func recoverRotation(w *workspace, a rotationRef) (any, error) {
	b, r, s, e := w.rotationFor(a)
	if e != nil {
		return nil, e
	}
	if r.Stage != "switching" || w.Actor != r.Next && w.Actor != s.Primary.ID {
		return nil, errors.New("只允许接管者或主会话继续已核验的中断切换")
	}
	return w.finishSwitch(b, r, s)
}

func (w *workspace) switchTask(r *rotation) error {
	if len(r.Owned) == 0 {
		return nil
	}
	t, e := w.task(r.Source.Task)
	if e != nil {
		return e
	}
	changed := false
	for _, id := range r.Owned {
		tr := t.Repos[id]
		if tr == nil || tr.Retired || tr.Owner != r.Source.ID && tr.Owner != r.Next {
			return errors.New("原任务写入者已变化，保留交接现场")
		}
		if tr.Owner == r.Next {
			continue
		}
		if tr.Parked == "" {
			g, e := w.checkout(t, id, false)
			if e != nil {
				return e
			}
			if e = g.idle(); e != nil {
				return e
			}
			tr.Attached = true
		}
		tr.Owner = r.Next
		changed = true
	}
	if changed {
		return t.save(w)
	}
	return nil
}

func (w *workspace) switchExperiments(r *rotation) error {
	for _, x := range r.Experiments {
		if valid(x.ID, x.Repo) != nil || x.Owner != r.Source.ID || x.State != "active" {
			return errors.New("实验交接范围异常")
		}
		file := "local/experiments/" + x.ID + "/" + x.Repo + ".yaml"
		var current experiment
		if e := w.read(file, &current); e != nil {
			return e
		}
		next := x
		next.Owner = r.Next
		if current == next {
			continue
		}
		if current != x {
			return errors.New("实验负责人或工作树记录已变化")
		}
		if e := w.save(file, next); e != nil {
			return e
		}
	}
	return nil
}

func (w *workspace) switchPrimary(r *rotation) error {
	d, e := w.desktopRecord()
	if e != nil {
		return e
	}
	if d.Primary != r.Source.ID {
		return nil
	}
	// Keep the verified setup, never transfer permission to archive any
	// unrelated chats from an earlier desktop initialization.
	d.Primary, d.Observed, d.Receipt = r.Next, r.Title, r.Evidence
	d.Plan.History, d.Plan.Selected = "keep", nil
	if d.Plan.Title == "rename" && r.Title != primaryTitle {
		d.Plan.Title = "keep"
	}
	return w.save(desktopFile, d)
}

func (w *workspace) finishSwitch(b rotationBook, r *rotation, s sessions) (any, error) {
	next := r.Source
	next.ID, next.Title = r.Next, r.Title
	old, target := s.find(r.Source.ID), s.find(r.Next)
	switch {
	case fingerprint(old) == fingerprint(r.Source) && target.ID == "":
		if e := w.switchTask(r); e != nil {
			return nil, e
		}
		if e := w.switchExperiments(r); e != nil {
			return nil, e
		}
		switch r.Source.Role {
		case "primary":
			if e := w.switchPrimary(r); e != nil {
				return nil, e
			}
			s.Primary = next
		case "operations":
			s.Operations = next
		default:
			for i, x := range s.Others {
				if x.ID == old.ID {
					s.Others[i] = next
				}
			}
		}
		if e := w.save(sessionsFile, s); e != nil {
			return nil, e
		}
	case old.ID == "" && fingerprint(target) == fingerprint(next):
		// Process exited between saving the session map and the final receipt.
	default:
		return nil, errors.New("会话绑定已被其他操作修改，不能覆盖")
	}
	r.Stage = "accepted"
	if !r.Archive {
		r.Stage = "retained"
	}
	return b.save(w, r)
}

type archiveArgs struct {
	rotationRef
	Action   string `json:"action"`
	Session  string `json:"session"`
	Last     string `json:"last_turn"`
	Safe     bool   `json:"safe_to_archive"`
	Evidence string `json:"evidence"`
	Archived bool   `json:"archived"`
	Receipt  string `json:"receipt"`
}

// Plan and record are separate host boundaries. A local save never implies
// an external archive. After a missed receipt the caller first re-reads the
// desktop state; it must not assign another successor.
func archiveRotation(w *workspace, a archiveArgs) (any, error) {
	b, r, s, e := w.rotationFor(a.rotationRef)
	if e != nil {
		return nil, e
	}
	if !r.Archive || (r.Stage != "accepted" && r.Stage != "archive_ready") || r.Source.ID != a.Session || s.find(a.Session).ID != "" ||
		s.find(r.Next).Role != r.Source.Role || w.Actor == r.Source.ID || safeObject(a) != nil {
		return nil, errors.New("只能处理已获授权且新会话已接管的原会话")
	}
	switch a.Action {
	case "keep":
		r.Stage = "retained"
	case "supplement":
		if valid(a.Last) != nil || a.Last == r.Last || !allPresent(a.Evidence) {
			return nil, errors.New("请补提取新增内容并记录复核依据")
		}
		r.Last, r.Stage, r.ArchiveCheck = a.Last, "accepted", ""
		r.Supplements = append(r.Supplements, a.Evidence)
	case "plan", "record":
		if !a.Safe || r.Last == "" || r.Last != a.Last || !w.Config.Rotation.Archive {
			return nil, errors.New("归档前需复核最新轮次、子会话、资源及范围，有新进展先补充交接")
		}
		if e = w.verifyNote(r); e != nil {
			return nil, e
		}
		if err := w.pictureClear(r.Source); err != nil {
			return nil, err
		}
		if a.Action == "plan" {
			if !allPresent(a.Evidence) || a.Archived || a.Receipt != "" {
				return nil, errors.New("先提供桌面核对依据，归档后再登记回执")
			}
			r.Stage, r.ArchiveCheck = "archive_ready", a.Evidence
		} else {
			if r.Stage != "archive_ready" || !a.Archived || !allPresent(a.Receipt) {
				return nil, errors.New("需先核实归档计划，再回读实际归档结果")
			}
			r.Stage, r.Receipt = "archived", a.Receipt
		}
	default:
		return nil, errors.New("请选择 plan、record、supplement 或 keep")
	}
	return b.save(w, r)
}
