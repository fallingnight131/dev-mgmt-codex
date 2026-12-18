package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

const rootCheckpoint = "state/root-migration.yaml"

// This local checkpoint precedes the first rename. It is independent of the
// workspace catalog, which may not yet exist when the process is interrupted.
type rootChange struct {
	Layout rootLayout `json:"layout"`
	State  string     `json:"state"`
	Owner  string     `json:"owner"`
}

func (w *workspace) rootChange() (rootChange, error) {
	var change rootChange
	err := optional(w.read(rootCheckpoint, &change))
	return change, err
}

func (w *workspace) rootOwner(l rootLayout) string {
	return fingerprint([]any{w.Root, w.Actor, l})
}

func (w *workspace) verifyRoot(dir string, l rootLayout) error {
	if err := plainGitEntry(dir, true); err != nil {
		return err
	}
	g := w.git(dir)
	if err := g.root(); err != nil {
		return err
	}
	links, err := w.rootLinks(dir, w.Root, filepath.Join(w.Root, l.Target))
	if err != nil {
		return err
	}
	if !slices.Equal(links, l.Linked) {
		return errors.New("关联工作树清单变化，停止修复")
	}
	if len(links) > 0 {
		if _, err = g.run("worktree", "repair"); err != nil {
			return err
		}
		for _, rel := range links {
			tree := w.git(filepath.Join(w.Root, rel))
			common, e := tree.common()
			if e != nil || !samePath(common, filepath.Join(dir, ".git")) {
				return errors.New("修复后工作树关联仍不匹配")
			}
		}
	}
	current, err := l.snapshot(g)
	if err != nil {
		return err
	}
	if current != l.Digest {
		return errors.New("分支、工作树、暂存区或本地改动发生变化，请核实原件")
	}
	return nil
}

func rootEntry(dir, name string) (string, error) {
	if name == ".git" {
		path := filepath.Join(dir, name)
		if err := plainGitEntry(dir, true); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return path, nil
	}
	if !portable(name) || reservedRootItem(name) {
		return "", errors.New("迁移清单含保留项目或非法路径")
	}
	return within(dir, name)
}

func (w *workspace) restoreRoot(ch rootChange) error {
	l := ch.Layout
	if ch.State != "moving" || ch.Owner != w.rootOwner(l) || valid(w.Actor, l.Repo) != nil || l.Target != "repos/"+l.Repo || len(l.Entries) == 0 || l.Entries[len(l.Entries)-1] != ".git" {
		return errors.New("没有属于本会话的可恢复根仓库清单")
	}
	dest, err := w.path(l.Target)
	if err != nil {
		return err
	}
	// A new or ambiguous file at either end must never be overwritten or
	// silently included in a retry. Validate all entries before restoring one.
	all, err := os.ReadDir(dest)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, d := range all {
		if !slices.Contains(l.Entries, d.Name()) {
			return fmt.Errorf("迁移目标存在额外条目 %q，保留现场", d.Name())
		}
	}
	var back []move
	for i, name := range l.Entries {
		if slices.Contains(l.Entries[:i], name) || slices.Contains(l.Keep, name) {
			return errors.New("迁移清单存在重复项或含已确认保留的条目")
		}
		src, e := rootEntry(w.Root, name)
		if e != nil {
			return e
		}
		dst, e := rootEntry(dest, name)
		if e != nil {
			return e
		}
		if exists(src) == exists(dst) {
			return fmt.Errorf("迁移条目 %q 两侧并存或同时缺失，保留现场", name)
		}
		if exists(dst) {
			back = append(back, move{dst, src})
		}
	}
	for _, m := range back {
		if err = renameNew(m.From, m.To); err != nil {
			return err
		}
	}
	if err = w.verifyRoot(w.Root, l); err != nil {
		return err
	}
	// Only this newly allocated, now empty, directory may be removed.
	if err = syscall.Rmdir(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	ch.State = "restored"
	return w.save(rootCheckpoint, ch)
}

func (w *workspace) relocateRoot(l rootLayout) error {
	dest, err := w.path(l.Target)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	ch := rootChange{Layout: l, State: "moving", Owner: w.rootOwner(l)}
	if err = w.save(rootCheckpoint, ch); err != nil {
		return errors.Join(err, syscall.Rmdir(dest))
	}
	apply := func() error {
		for _, name := range l.Entries {
			src, e := rootEntry(w.Root, name)
			if e != nil {
				return e
			}
			if err := renameNew(src, filepath.Join(dest, name)); err != nil {
				return err
			}
		}
		if e := w.verifyRoot(dest, l); e != nil {
			return e
		}
		verified := ch
		verified.State = "verified"
		return w.save(rootCheckpoint, verified)
	}
	if err = apply(); err != nil {
		if rollback := w.restoreRoot(ch); rollback != nil {
			return fmt.Errorf("ROOT_RECOVERY_REQUIRED %w", errors.Join(err, rollback))
		}
		return fmt.Errorf("已恢复根仓库原位置: %w", err)
	}
	return nil
}

type recoverRootArgs struct {
	Plan    string `json:"plan"`
	Confirm bool   `json:"confirm"`
}

func recoverRoot(w *workspace, a recoverRootArgs) (any, error) {
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	ch, err := w.rootChange()
	if err != nil {
		return nil, err
	}
	if a.Plan != fingerprint(ch) {
		return nil, errors.New("STALE_PLAN 请重新核对根仓库恢复清单")
	}
	if err = w.restoreRoot(ch); err != nil {
		return nil, err
	}
	return Object{"state": "restored", "repo": ch.Layout.Repo}, nil
}
