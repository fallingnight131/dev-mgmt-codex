package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Operators own stop, rebind and health checks. The CLI never executes an
// untrusted launcher from a workspace, nor treats a rename as a health check.
type runtimeHandoff struct {
	Kind     string   `json:"kind"`
	Services []string `json:"services"`
	Offline  string   `json:"offline"`
	Bindings string   `json:"bindings"`
	Verify   string   `json:"verify"`
	Rollback string   `json:"rollback"`
}

type runtimeTransfer struct {
	State      string                  `json:"state"`
	Owner      string                  `json:"owner"`
	Handoff    runtimeHandoff          `json:"handoff"`
	Moves      []move                  `json:"moves"`
	Edits      map[string]reviewedFile `json:"edits,omitempty"`
	Previous   map[string]string       `json:"previous,omitempty" yaml:"previous,omitempty"`
	Links      []pathUpdate            `json:"links,omitempty"`
	Containers bool                    `json:"containers"`
	Evidence   string                  `json:"evidence,omitempty"`
	Actor      string                  `json:"actor,omitempty"`
}

func (t *runtimeTransfer) pending() bool {
	return t != nil && t.State != "verified" && t.State != "rolled_back"
}

func (w *workspace) runtimeIdle(containers bool, roots []string) error {
	if err := w.checkInterrupted(); err != nil {
		return err
	}
	busy, err := w.frozen()
	if err != nil {
		return err
	}
	if busy {
		return errors.New("正在验收，等待释放后再迁移")
	}
	old, err := w.liveRecord(nil)
	if err != nil {
		return err
	}
	if old.Version != "" || len(old.Services) > 0 {
		return errors.New("原方案仍有服务，请先交接")
	}
	live, err := w.instances()
	if err != nil {
		return err
	}
	for id, instance := range live {
		if instance.Version != "" || len(instance.Services) > 0 {
			return fmt.Errorf("运行实例 %s 仍在占用，请先交接", id)
		}
	}
	if containers {
		state, rows := w.dockerInventory(roots)
		if state != "checked" {
			return errors.New("无法核对本机 Docker，未确认停机")
		}
		for _, row := range rows {
			if !slices.Contains([]string{"exited", "created", "dead"}, row.State) {
				return errors.New("发现可能关联的活动容器，请由运维先核实并交接")
			}
		}
	}
	return nil
}

func (w *workspace) planRuntime(a initArgs, j journal, p *initReview) error {
	info := &p.Inspection
	h := a.Runtime
	if len(info.Runtime) == 0 {
		if h != nil {
			return errors.New("运行交接须指定本机运行目录迁移")
		}
		return nil
	}
	if h == nil {
		info.Blocked = append(info.Blocked, "运行环境先交给运维核实。接管后按单独的 reorganize 清单提供 runtime 交接和停机依据")
		return nil
	}
	if len(a.Retain)+len(a.RemoveEmpty) > 0 || len(info.Runtime)+len(info.Local) != len(a.Moves) {
		return errors.New("运行迁移单独成批，只可一并移交本机快照、备份和引用，验收后再清理空目录")
	}
	if !slices.Contains([]string{"compose", "docker", "native", "mixed"}, h.Kind) || len(h.Services) == 0 || valid(h.Services...) != nil ||
		strings.TrimSpace(h.Offline) == "" || strings.TrimSpace(h.Bindings) == "" || strings.TrimSpace(h.Verify) == "" || strings.TrimSpace(h.Rollback) == "" || safeObject(h) != nil {
		return errors.New("提供脱敏的运行方式、服务、已停机或未运行依据、挂载、验证和回退方案")
	}
	for _, m := range a.Moves {
		if j.Moves[m.From+" -> "+m.To] != "" {
			return errors.New("运行清单含旧迁移，先核实实际路径")
		}
	}
	for name, edit := range p.Updates {
		if _, err := undoLinkData(name, edit, a.PathUpdates); err != nil {
			return err
		}
	}
	if err := w.runtimeIdle(a.Containers, info.Runtime); err != nil {
		info.Blocked = append(info.Blocked, err.Error())
	}
	p.Questions = append(p.Questions, initQuestion{ID: "layout:runtime", Subject: "已核实停机和回退方案，迁移清单中的运行目录并等待运维验证？", Options: []string{"move", "replan"}})
	return nil
}

// Store only reviewed path pairs and digests. Reject ambiguous reverse edits
// before moving anything, rather than saving a second copy of a config.
func undoLinkData(name string, edit reviewedFile, links []pathUpdate) ([]byte, error) {
	var inverse []pathUpdate
	for _, u := range links {
		if u.File == name {
			inverse = append(inverse, pathUpdate{From: u.To, To: u.From, Count: u.Count})
		}
	}
	raw, e := replaceLinks(edit.data, inverse)
	if e != nil || digest(raw) != edit.Before {
		return nil, errors.New("运行引用不能精确回退，请拆分或消除歧义")
	}
	return raw, nil
}

func (w *workspace) beginRuntime(a initArgs, p initReview, j *journal) error {
	// One guide can link to both a prior export and today's runtime. Save its
	// prior receipt so a rollback only undoes this batch.
	previous := map[string]string{}
	for _, edit := range p.Updates {
		if receipt := j.Updates[edit.Path]; receipt != "" {
			previous[edit.Path] = receipt
		}
	}
	j.Transfer = &runtimeTransfer{State: "moving", Owner: w.Actor, Handoff: *a.Runtime, Moves: a.Moves, Links: a.PathUpdates, Edits: p.Updates, Previous: previous, Containers: a.Containers}
	return w.save(journalFile, j)
}

type runtimeDecision struct {
	Plan     string `json:"plan"`
	Action   string `json:"action"`
	Evidence string `json:"evidence"`
	Confirm  bool   `json:"confirm"`
}

func resolveRuntime(w *workspace, a runtimeDecision) (any, error) {
	if err := w.require("primary", "operations"); err != nil {
		return nil, err
	}
	var j journal
	if err := w.read(journalFile, &j); err != nil {
		return nil, err
	}
	t := j.Transfer
	plan := fingerprint([]any{w.Root, w.Actor, j})
	if !a.Confirm {
		return Object{"runtime": t, "plan": plan, "next": "verify 需回读挂载、脚本和健康检查。异常时先停机并确认 rollback，回到原位后另行核实服务。"}, nil
	}
	if !t.pending() || plan != a.Plan || strings.TrimSpace(a.Evidence) == "" || safeText(a.Evidence) != nil {
		return nil, errors.New("核对当前运行迁移、计划和脱敏回执")
	}
	if a.Action == "rollback" && t.State != "verifying" {
		if err := w.require("primary"); err != nil {
			return nil, err
		}
		release, err := w.lock("preview-watch")
		if err != nil {
			return nil, err
		}
		defer release()
		var roots []string
		for _, m := range t.Moves {
			roots = append(roots, m.From, m.To)
		}
		if err = w.runtimeIdle(t.Containers, roots); err != nil {
			return nil, err
		}
		if err = w.rollbackRuntime(&j); err != nil {
			return nil, err
		}
		t.State = "rolled_back"
	} else if a.Action == "verify" && (t.State == "verify" || t.State == "verifying") {
		for _, m := range t.Moves {
			src, e1 := w.path(m.From)
			dst, e2 := w.path(m.To)
			if e1 != nil || e2 != nil || exists(src) || !exists(dst) || j.Moves[m.From+" -> "+m.To] != "verified" {
				return nil, errors.New("运行目录位置不符，请核对现场")
			}
		}
		for _, edit := range t.Edits {
			raw, _, err := w.readLinkFile(edit.Path)
			if err != nil || digest(raw) != edit.After {
				return nil, errors.New("交接后引用已变，先核实现场")
			}
		}
		// Once index publication begins, a retry may only finish the verified
		// handoff. Reversing paths then could strand a remapped guide index.
		if t.State == "verify" {
			t.State = "verifying"
			if err := w.save(journalFile, &j); err != nil {
				return nil, err
			}
		}
		if err := w.finishLayout(initArgs{Moves: t.Moves}, initReview{Updates: t.Edits}, &j); err != nil {
			return nil, err
		}
		t.State = "verified"
	} else {
		return nil, errors.New("移动或回退中断只能 rollback，验证写入中断只能 verify")
	}
	t.Actor, t.Evidence = w.Actor, a.Evidence
	return w.saveLayout(&j)
}

// Every step is repeatable after interruption. Never merge two paths or
// overwrite an operator's edits while undoing this particular transfer.
func (w *workspace) rollbackRuntime(j *journal) error {
	t := j.Transfer
	var reverse []move
	for _, m := range t.Moves {
		src, e1 := w.path(m.From)
		dst, e2 := w.path(m.To)
		if e1 != nil || e2 != nil || protected(m.From) || privateFolder(m.From) || !localTarget(m.To) || exists(src) == exists(dst) || t.State == "verify" && !exists(dst) {
			return errors.New("运行迁移出现重名、缺失或异常路径，保留现场")
		}
		if exists(dst) {
			if j.Moves[m.From+" -> "+m.To] == "" {
				return errors.New("缺少迁移凭据")
			}
			if _, err := w.inspectMove(m, nil); err != nil {
				return err
			}
			reverse = append(reverse, m)
		}
	}
	restore := map[string]reviewedFile{}
	for before, f := range t.Edits {
		path := movedName(before, reverse)
		if movedName(before, t.Moves) != f.Path || protected(before) && !moveTarget(before) || strings.HasPrefix(before, meta+"/local/") {
			return errors.New("引用改写清单不匹配")
		}
		raw, _, err := w.readLinkFile(path)
		if err != nil {
			return err
		}
		if digest(raw) == f.Before {
			continue
		}
		if digest(raw) != f.After {
			return errors.New("引用文件已有其他改动，保留现场")
		}
		f.data = raw
		f.data, err = undoLinkData(before, f, t.Links)
		if err != nil {
			return err
		}
		restore[path] = f
	}
	t.State = "rolling_back"
	if err := w.save(journalFile, j); err != nil {
		return err
	}
	for _, name := range keys(restore) {
		f := restore[name]
		if err := replaceFile(filepath.Join(w.Root, name), f.data, func(tmp string) error {
			raw, mode, e := w.readLinkFile(name)
			if e != nil || digest(raw) != f.After {
				return errors.New("回退中引用发生变化")
			}
			return os.Chmod(tmp, mode)
		}); err != nil {
			return err
		}
	}
	for _, m := range slices.Backward(reverse) {
		if err := renameNew(filepath.Join(w.Root, m.To), filepath.Join(w.Root, m.From)); err != nil {
			return err
		}
	}
	for _, m := range t.Moves {
		delete(j.Moves, m.From+" -> "+m.To)
	}
	for _, f := range t.Edits {
		if receipt := t.Previous[f.Path]; receipt != "" {
			j.Updates[f.Path] = receipt
		} else {
			delete(j.Updates, f.Path)
		}
	}
	return nil
}
