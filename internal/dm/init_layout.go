package dm

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

type layoutItem struct {
	Path      string       `json:"path"`
	State     string       `json:"state"`
	Note      string       `json:"note"`
	Kind      string       `json:"kind,omitempty"`
	Suggested string       `json:"suggested,omitempty"`
	Parts     []layoutItem `json:"parts,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
}

type retentionReceipt struct {
	Scope      string `json:"scope"`
	RecordedBy string `json:"recorded_by" yaml:"recorded_by"`
	At         string `json:"at"`
}

func standardEntry(name string) bool {
	return slices.Contains([]string{meta, ".git", "repos", "references", "worktrees", "artifacts", "docs", "readme.md", "agents.md", "agents.override.md"}, strings.ToLower(name))
}

// Inspect only names and directory emptiness. Secret stores and old linked
// checkouts are not document trees to scan, move or prune.
func (w *workspace) layoutReview(j journal) ([]layoutItem, error) {
	var list []layoutItem
	if j.Mode != organizeMode && !j.Reorganized {
		return list, nil
	}
	rootGit := exists(filepath.Join(w.Root, ".git"))
	entries, e := os.ReadDir(w.Root)
	if e != nil {
		return nil, e
	}
	for _, d := range entries {
		name := d.Name()
		if standardEntry(name) {
			continue
		}
		item := layoutItem{Path: name, State: "review", Note: "按用途归类，核对原路径、目标和引用"}
		switch strings.ToLower(name) {
		case ".agent", ".workspace":
			item.Note = "核对现行规则与调用，提取记忆和待办，分开迁移脚本、手册和历史证据"
		case ".worktrees":
			item.Note = "核实 Git 与会话关联，已有工作树单独交接"
		case "archives":
			item.Note = "区分旧仓库、交付件、审计和日志，保留历史语境与路径映射"
		case "issues":
			item.Note = "调研文档迁入 docs/research，问题草稿按结构登记，检查残留空目录"
		case "operations":
			item.Note = "分开整理运维脚本、手册、日志和交付件，同步核实调用路径"
		default:
			if privateFolder(name) || protected(name) {
				item.State, item.Note = "protected", "受保护条目，仅核对引用，不读取或自动移动"
			} else if rootGit {
				continue
			}
		}
		w.checkRetention(&item, j)
		if item.State == "review" && d.IsDir() && d.Type()&os.ModeIrregular == 0 {
			children, err := os.ReadDir(filepath.Join(w.Root, name))
			if err == nil && len(children) == 0 {
				item.State, item.Note = "empty", "可单独确认清理空目录"
			}
		}
		list = append(list, item)
	}
	dir, err := w.path("worktrees")
	if err != nil {
		return nil, err
	}
	trees, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, d := range trees {
		if slices.Contains([]string{"tasks", "experiments", "preview", "integration"}, d.Name()) {
			continue
		}
		path := "worktrees/" + d.Name()
		item := layoutItem{Path: path, State: "review", Note: "核实现有工作树组和项目脚本，禁止直接剪切"}
		w.checkRetention(&item, j)
		list = append(list, item)
	}
	return list, nil
}

func (w *workspace) reviewLayout(a initArgs, j journal) error {
	if len(a.Retain)+len(a.RemoveEmpty) == 0 {
		return nil
	}
	if a.Mode != organizeMode {
		return errors.New("仅在整理式接管中确认目录处理方式")
	}
	for path, reason := range a.Retain {
		p, e := w.path(path)
		if e != nil || !exists(p) || standardEntry(path) || strings.TrimSpace(reason) == "" || safeText(reason) != nil ||
			(!portable(path) && !(strings.HasPrefix(path, "worktrees/") && portable(strings.TrimPrefix(path, "worktrees/")))) || movedName(path, a.Moves) != path {
			return errors.New("请为留在原位的顶层条目或旧工作树组提供有效路径和脱敏原因")
		}
	}
	for i, name := range a.RemoveEmpty {
		if !portable(name) || standardEntry(name) || protected(name) || privateFolder(name) || strings.HasPrefix(name, ".") || a.Retain[name] != "" || slices.Contains(a.RemoveEmpty[:i], name) || exists(filepath.Join(w.Root, ".git")) {
			return errors.New("只允许单独确认清理工作区内非保留的顶层空目录")
		}
		path, e := w.path(name)
		if e != nil {
			return e
		}
		children, e := os.ReadDir(path)
		if os.IsNotExist(e) && slices.Contains(j.Empty, name) {
			continue
		}
		if e != nil {
			return e
		}
		for _, d := range children {
			if !slices.ContainsFunc(a.Moves, func(m move) bool { return m.From == name+"/"+d.Name() }) {
				return fmt.Errorf("目录 %s 含未列入迁移的内容，拒绝清理", name)
			}
		}
	}
	return nil
}

// A reason from an older release is useful context, never a user decision.
// Bind the exception to the planned remainder of a mixed directory. Do not
// descend into private stores, checkouts or the contents of live databases.
func (w *workspace) retentionStamp(path, reason string, moves []move) (string, error) {
	p, err := w.path(path)
	if err != nil {
		return "", err
	}
	st, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	var children []string
	if st.IsDir() && !protected(path) && !privateFolder(path) && !strings.HasPrefix(path, "worktrees/") && !exists(filepath.Join(p, ".git")) {
		entries, err := os.ReadDir(p)
		if err != nil {
			return "", err
		}
		for _, d := range entries {
			name := path + "/" + d.Name()
			if movedName(name, moves) == name {
				children = append(children, d.Type().String()+d.Name())
			}
		}
	}
	return fingerprint([]any{path, reason, st.Mode().Type(), children}), nil
}

func (w *workspace) checkRetention(item *layoutItem, j journal) {
	reason := j.Retained[item.Path]
	if reason == "" {
		return
	}
	item.State, item.Note = "review_retention", "旧理由或范围已变，需重新选择。"+reason
	if stamp := j.Reviewed[item.Path].Scope; stamp != "" {
		if current, err := w.retentionStamp(item.Path, reason, nil); err == nil && current == stamp {
			item.State, item.Note = "retained", reason
		}
	}
}

func (w *workspace) planLayout(a initArgs, j journal, p *initReview) error {
	if err := w.reviewLayout(a, j); err != nil {
		return err
	}
	if len(a.RemoveEmpty) > 0 {
		p.Questions = append(p.Questions, initQuestion{ID: "layout:empty", Subject: "仅清理迁出后为空的已列目录？", Options: []string{"remove", "replan"}})
	}
	if len(a.Retain) > 0 {
		p.Remainder = map[string]string{}
	}
	for _, path := range slices.Sorted(maps.Keys(a.Retain)) {
		reason := a.Retain[path]
		stamp, err := w.retentionStamp(path, reason, a.Moves)
		if err != nil {
			return err
		}
		p.Remainder[path] = stamp
		if stamp != j.Reviewed[path].Scope || reason != j.Retained[path] {
			p.Questions = append(p.Questions, initQuestion{ID: "layout:retain:" + path,
				Subject: path + " 的剩余内容是否重新规划迁移并修正引用，或确认原位保留？理由为 " + reason, Options: []string{"replan", "retain"}})
		}
	}
	return nil
}

func (w *workspace) recordLayout(a initArgs, p initReview, j *journal) error {
	for path := range j.Retained {
		if movedName(path, a.Moves) != path || slices.Contains(a.RemoveEmpty, path) {
			delete(j.Retained, path)
			delete(j.Reviewed, path)
		}
	}
	if len(p.Remainder) == 0 {
		return nil
	}
	if j.Retained == nil {
		j.Retained = map[string]string{}
	}
	if j.Reviewed == nil {
		j.Reviewed = map[string]retentionReceipt{}
	}
	for path, expected := range p.Remainder {
		reason := a.Retain[path]
		if stamp, err := w.retentionStamp(path, reason, nil); err != nil || stamp != expected {
			return fmt.Errorf("STALE_PLAN %s 的保留范围已变化，请重新核对", path)
		}
		if a.Answers["layout:retain:"+path] == "retain" {
			j.Retained[path], j.Reviewed[path] = reason, retentionReceipt{Scope: expected, RecordedBy: w.Actor, At: now()}
		}
	}
	return nil
}

func (w *workspace) cleanupEmpty(names []string, j *journal) error {
	for _, name := range names {
		dir, e := w.path(name)
		if e != nil {
			return e
		}
		if !slices.Contains(j.Empty, name) {
			j.Empty = append(j.Empty, name)
			if e = w.save(journalFile, j); e != nil {
				return e
			}
		}
		// Rmdir never deletes a replacement file or recursively touches new content.
		if e = syscall.Rmdir(dir); e != nil && !os.IsNotExist(e) {
			return fmt.Errorf("空目录清理已停止 %s: %w", name, e)
		}
	}
	return nil
}

func completion(j journal, desktop Object, layout []layoutItem) string {
	if j.State != "configured" || desktop["state"] != "complete" || j.Transfer.pending() || j.PendingLayout != nil {
		return "pending"
	}
	for _, item := range layout {
		if item.State != "retained" {
			return "pending"
		}
	}
	return "complete"
}
