package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Only a detached worktree whose location and last HEAD are recorded by this
// workspace may be reused. A task checkout is never reset by the operator.
func (w *workspace) integrationTree(run *instanceRun, id string) (git, string, error) {
	p, e := w.path("worktrees", "integration", run.Target.ID, id)
	if e != nil || run.Directories[id] != w.rel(p) {
		return git{}, "", errors.New("集成目录与实例不符")
	}
	_, g, e := w.repo(id)
	if e != nil {
		return git{}, "", e
	}
	return g, p, nil
}
func (w *workspace) verifyInstance(run *instanceRun) error {
	for _, id := range keys(run.Directories) {
		if run.Direct[id] != "" {
			continue
		}
		g, p, e := w.integrationTree(run, id)
		if e != nil {
			return e
		}
		if e = (transition{ID: id, Original: g, Path: p, Before: run.Code.Heads[id], After: run.Code.Heads[id]}).verify(); e != nil {
			return e
		}
	}
	return nil
}

func (w *workspace) priorPreview(run *instanceRun, old runtimeStatus) (previewState, error) {
	if run == nil {
		return w.preview()
	}
	if old.Version == "" {
		return previewState{}, nil
	}
	if e := w.verifyInstance(old.Run); e != nil {
		return previewState{}, e
	}
	return previewState{Current: &old.Run.Code}, nil
}

type checkoutReceipt struct {
	Commit string `json:"commit"`
	Next   string `json:"next,omitempty"`
}

func (w *workspace) installInstance(run, previous *instanceRun) error {
	for _, id := range keys(run.Directories) {
		if run.Direct[id] != "" {
			continue
		}
		g, p, e := w.integrationTree(run, id)
		if e != nil {
			return e
		}
		file := "state/operations/checkouts/" + run.Target.ID + "/" + id + ".yaml"
		var rec checkoutReceipt
		if e = optional(w.read(file, &rec)); e != nil {
			return e
		}
		sha := run.Code.Heads[id]
		if !objectID(sha) {
			return errors.New("无效的集成提交")
		}
		present := exists(p)
		if present {
			tree, e := linked(p, g, "")
			if e != nil {
				return e
			}
			head, e := tree.rev("HEAD")
			if e != nil || !objectID(head) || head != rec.Commit && head != rec.Next {
				return fmt.Errorf("集成工作树 %s 已被修改或不属于当前实例", id)
			}
			rec.Commit = head
			if previous != nil && previous.Directories[id] == run.Directories[id] && previous.Code.Heads[id] != head && head != sha {
				return errors.New("集成工作树已发生变化")
			}
		}
		rec.Next = sha
		if e = w.save(file, rec); e != nil {
			return e
		}
		if present {
			e = (transition{ID: id, Original: g, Path: p, Before: rec.Commit, After: sha}).apply()
		} else {
			if e = os.MkdirAll(filepath.Dir(p), 0700); e == nil {
				_, e = g.run("worktree", "add", "--quiet", "--detach", p, sha)
			}
		}
		if e != nil {
			return e
		}
		if e = w.save(file, checkoutReceipt{Commit: sha}); e != nil {
			return e
		}
	}
	return w.verifyInstance(run)
}

func (w *workspace) undoInstance(run, previous *instanceRun) error {
	if previous == nil {
		return nil
	}
	return w.installInstance(previous, run)
}
