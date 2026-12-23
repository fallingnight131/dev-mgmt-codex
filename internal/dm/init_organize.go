package dm

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type layoutBatch struct {
	Moves []move                  `json:"moves"`
	Links []pathUpdate            `json:"path_updates,omitempty" yaml:"path_updates,omitempty"`
	Files map[string]reviewedFile `json:"files,omitempty" yaml:"files,omitempty"`
}

type layoutInspection struct {
	Pending *layoutBatch      `json:"pending_layout,omitempty"`
	Stamps  map[string]string `json:"source_stamps,omitempty"`
	Local   []string          `json:"local,omitempty"`
	Runtime []string          `json:"runtime,omitempty"`
	Links   []pathUpdate      `json:"suggested_path_updates,omitempty"`
	Manual  []string          `json:"manual_review,omitempty"`
	Blocked []string          `json:"blocked,omitempty"`
}

func (w *workspace) checkReorganization(a initArgs, j journal) error {
	if !w.initialized() || j.State == "in_progress" || j.Relocation != "" || exists(filepath.Join(w.Root, ".git")) {
		return errors.New("重新整理需要已接管的工作区。先完成中断的初始化或单独交接根仓库")
	}
	if a.Desktop != nil || a.Ops != "" || a.Identity != "" || a.Alias != "" || len(a.Catalog.Repos)+len(a.Catalog.References)+len(a.Conflicts)+len(a.Rules)+len(a.RootKeep) > 0 {
		return errors.New("重新整理只接受目录清单、引用和运行交接，不能同时更改仓库、规则、身份或会话")
	}
	return w.require("primary")
}

// Relocating a registered path also changes task and checkout ownership. A
// layout-only pass never silently re-registers repositories or references.
func (w *workspace) touchesCatalog(m move, c catalog) bool {
	overlaps := func(name string) bool {
		if filepath.IsAbs(name) {
			rel, err := filepath.Rel(w.Root, name)
			if err != nil || !filepath.IsLocal(rel) {
				return false
			}
			name = rel
		}
		if name == "" {
			return false
		}
		key := strings.ToLower(filepath.ToSlash(filepath.Clean(name))) + "/"
		for _, path := range []string{m.From, m.To} {
			target := strings.ToLower(path) + "/"
			if strings.HasPrefix(target, key) || strings.HasPrefix(key, target) {
				return true
			}
		}
		return false
	}
	for _, r := range c.Repos {
		if overlaps(r.Path) {
			return true
		}
	}
	for _, r := range c.References {
		if overlaps(r.Path) {
			return true
		}
	}
	return false
}

func (w *workspace) inspectLayout(a initArgs, j journal, p *initReview) error {
	info := &p.Inspection
	if len(a.Moves) > 0 {
		info.Stamps = map[string]string{}
		if err := p.Index.checkLocalGuides(a.Moves); err != nil {
			return err
		}
	}
	for _, m := range a.Moves {
		if a.Reorganize && w.touchesCatalog(m, p.Catalog) {
			return errors.New("目录清单涉及已登记的仓库或参考，请单独交接")
		}
		kind, err := w.inspectMove(m, info.Stamps)
		if err != nil {
			return err
		}
		if a.Reorganize && kind == "repository" {
			return errors.New("仓库迁移需要单独核对登记，不能作为普通资料重新整理")
		}
		if kind == "runtime" {
			info.Runtime = append(info.Runtime, m.From)
		} else if localTarget(m.To) {
			info.Local = append(info.Local, m.From)
		}
	}
	if len(info.Local) > 0 {
		p.Questions = append(p.Questions, initQuestion{ID: "layout:local", Subject: "按清单以原权限迁移本机资料并核实索引和恢复入口？", Options: []string{"move", "replan"}})
	}
	if err := w.planRuntime(a, j, p); err != nil {
		return err
	}
	if len(a.Moves)+len(a.KeepLinks) > 0 {
		if err := w.suggestLinks(a, p); err != nil {
			return err
		}
		if len(info.Links) > 0 {
			info.Blocked = append(info.Blocked, "请核对 suggested_path_updates，补入 path_updates 或显式标明无需修正的引用")
		}
	}
	return nil
}

// Preserve the existing mode, pending branch handoffs and desktop receipts.
// For interrupted moves replay the same proposal against the surviving paths.
func (w *workspace) reorganize(a initArgs, p initReview, j *journal) (any, error) {
	if len(a.Moves)+len(a.RemoveEmpty)+len(a.Retain)+len(a.PathUpdates) == 0 {
		return nil, errors.New("没有待执行的整理项，保留现有设置")
	}
	j.Reorganized = true
	if j.State == "" {
		j.State = "configured"
	}
	if a.Runtime != nil {
		release, err := w.lock("preview-watch")
		if err != nil {
			return nil, err
		}
		defer release()
		if err := w.beginRuntime(a, p, j); err != nil {
			return nil, err
		}
	} else if len(a.Moves) > 0 && j.PendingLayout == nil {
		j.PendingLayout = &layoutBatch{Moves: a.Moves, Links: a.PathUpdates, Files: p.Updates}
		if err := w.save(journalFile, j); err != nil {
			return nil, err
		}
	}
	for _, m := range a.Moves {
		if err := w.moveOne(m, j); err != nil {
			return nil, err
		}
	}
	if err := w.applyUpdates(a.PathUpdates, p, j); err != nil {
		return nil, err
	}
	if err := w.cleanupEmpty(a.RemoveEmpty, j); err != nil {
		return nil, err
	}
	if a.Runtime != nil {
		j.Transfer.State = "verify"
	} else {
		if err := w.finishLayout(a, p, j); err != nil {
			return nil, err
		}
		j.PendingLayout = nil
	}
	return w.saveLayout(j)
}

func (w *workspace) finishLayout(a initArgs, p initReview, j *journal) error {
	if err := w.recordLayout(a, p, j); err != nil {
		return err
	}
	c, err := w.conventions()
	if err != nil {
		return err
	}
	before := fingerprint(c)
	// A crash may have happened after replacing a guide but before indexing
	// it. Only restore its approved digest when the exact update survived.
	if pending := j.PendingLayout; pending != nil {
		for name, f := range pending.Files {
			if c.Sources[name] == f.Before {
				raw, _, err := w.readLinkFile(f.Path)
				if err == nil && digest(raw) == f.After {
					c.Sources[name] = f.After
				}
			}
		}
	}
	for file, update := range p.Updates {
		if c.Sources[file] == update.Before {
			c.Sources[file] = update.After
		}
	}
	c.remap(a.Moves)
	if fingerprint(c) != before {
		if err = w.save(conventionsFile, c); err != nil {
			return err
		}
	}
	return nil
}

func (w *workspace) saveLayout(j *journal) (any, error) {
	j.Updated = now()
	if err := w.save(journalFile, j); err != nil {
		return nil, err
	}
	layout, err := w.layoutReview(*j)
	if err != nil {
		return nil, err
	}
	return Object{"mode": j.Mode, "reorganize": true, "state": j.State, "layout_review": layout, "runtime": j.Transfer,
		"next": "用 status 查看 completion 和剩余项。运行环境迁移后按 init runtime 的核验清单交接。"}, nil
}

func (c conventionIndex) checkLocalGuides(moves []move) error {
	paths := slices.Clone(c.Extra)
	for _, d := range c.Decisions {
		paths = append(paths, d.Question.Sources...)
	}
	for _, path := range paths {
		if protected(movedName(path, moves)) {
			return fmt.Errorf("先交接已引用的规范 %s，不能迁入受保护区域", path)
		}
	}
	return nil
}
