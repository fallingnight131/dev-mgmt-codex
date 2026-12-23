package dm

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Legacy receipts remain read-only for existing acceptance, shutdown and retention.
const previewFile = "state/preview.yaml"
const acceptanceFile = "state/acceptance.yaml"

type inputTask struct {
	ID      string              `json:"id"`
	Repos   map[string]snapshot `json:"repositories" yaml:"repositories"`
	Depends []string            `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
}
type target struct {
	Base string `json:"base"`
	SHA  string `json:"sha"`
}
type composition struct {
	Volatile map[string]string `json:"volatile,omitempty" yaml:"volatile,omitempty"`
	Branch   string            `json:"branch"`
	Bases    map[string]target `json:"bases"`
	Tasks    []inputTask       `json:"tasks"`
}

func (c composition) find(id string) (inputTask, bool) {
	for _, x := range c.Tasks {
		if x.ID == id {
			return x, true
		}
	}
	return inputTask{}, false
}

type version struct {
	Preparing string            `json:"preparing,omitempty" yaml:"preparing,omitempty"`
	ID        string            `json:"id"`
	Input     composition       `json:"input"`
	Heads     map[string]string `json:"heads"`
	Created   string            `json:"created"`
}
type previewState struct {
	Current   *version          `json:"current,omitempty" yaml:"current,omitempty"`
	Candidate *version          `json:"candidate,omitempty" yaml:"candidate,omitempty"`
	Previous  string            `json:"previous,omitempty"`
	Pending   *composition      `json:"pending,omitempty" yaml:"pending,omitempty"`
	Status    string            `json:"status"`
	Blocked   map[string]string `json:"blocked,omitempty"`
	Conflicts []string          `json:"conflicts,omitempty"`
}

func (w *workspace) preview() (previewState, error) {
	var s previewState
	e := optional(w.read(previewFile, &s))
	return s, e
}
func (w *workspace) frozen() (bool, error) {
	var a struct{ Active *struct{ ID string } }
	err := optional(w.read(acceptanceFile, &a))
	return a.Active != nil, err
}

// Retain the original fields when reading archived conflict reports.
type collision struct {
	ID    string      `json:"id"`
	Input composition `json:"input"`
	At    string      `json:"at"`
	Repo  string      `json:"repo"`
	Task  string      `json:"task"`
	Paths []string    `json:"paths"`
}

func (w *workspace) compose(c composition) (version, *collision, error) {
	v := version{ID: "preview-" + fingerprint(c)[:24], Input: c, Heads: map[string]string{}, Created: now()}
	var prior version
	err := w.read("state/previews/"+v.ID+".yaml", &prior)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return v, nil, err
	}
	if err == nil {
		if prior.ID != v.ID || fingerprint(prior.Input) != fingerprint(c) {
			return v, nil, errors.New("已有预览记录与本次输入不符，保留现场")
		}
		if prior.Preparing != "" {
			err := w.retainPreview(prior)
			prior.Preparing = ""
			return prior, nil, err
		}
		retained, e := w.retained(prior)
		if e != nil {
			return v, nil, e
		}
		if retained {
			return prior, nil, nil
		}
	}
	for _, id := range keys(c.Bases) {
		_, g, e := w.repo(id)
		if e != nil {
			return v, nil, e
		}
		who, e := w.person(id, "")
		if e != nil {
			return v, nil, e
		}
		g = g.as(who)
		first := c.Bases[id].SHA
		current := first
		for _, x := range c.Tasks {
			s, ok := x.Repos[id]
			if !ok || s.Commit == first || s.Commit == current {
				continue
			}
			// Only permit an unrelated root for the first commit of an
			// initially empty repository, never to mask a wrong baseline.
			args := []string{"merge-tree", "--write-tree", "--name-only", "-z"}
			if xbase, e := g.rev("refs/dev-mgmt/empty-base"); e != nil {
				return v, nil, e
			} else if xbase == first {
				args = append(args, "--allow-unrelated-histories")
			}
			out, code, e := g.exec(nil, append(args, current, s.Commit)...)
			if code == 1 {
				parts := paths(string(out))
				conflict := &collision{Repo: id, Task: x.ID}
				for i := 1; i < len(parts) && parts[i] != ""; i++ {
					conflict.Paths = append(conflict.Paths, parts[i])
				}
				return v, conflict, nil
			}
			if e != nil {
				return v, nil, e
			}
			tree, _, _ := strings.Cut(string(out), "\x00")
			current, e = g.tempCommit(strings.TrimSpace(tree), current, s.Commit)
			if e != nil {
				return v, nil, e
			}
		}
		v.Heads[id] = current
	}
	return v, nil, w.retainPreview(v)
}

type transition struct {
	ID            string
	Original      git
	Path          string
	Branch        string
	Before, After string
}

func (t transition) verify() error {
	if !objectID(t.Before) || !objectID(t.After) {
		return errors.New("无效的预览记录")
	}
	g, e := linked(t.Path, t.Original, t.Branch)
	if e != nil {
		return e
	}
	if e = g.idle(); e != nil {
		return e
	}
	sha, e := g.rev("HEAD")
	if e != nil {
		return e
	}
	clean, e := g.clean(false)
	if e != nil {
		return e
	}
	if sha != t.Before || !clean {
		return fmt.Errorf("PREVIEW_MODIFIED %s 预览工作树已被外部修改", t.ID)
	}
	if t.Before != t.After {
		return g.overlap(t.After)
	}
	return nil
}
func (t transition) apply() error {
	if e := t.verify(); e != nil {
		return e
	}
	if t.Before == t.After {
		return nil
	}
	if t.Branch != "" {
		return errors.New("仅可切换分离 HEAD 的实例工作树")
	}
	_, e := t.Original.checkoutAt(t.Path).run("reset", "--keep", t.After)
	return e
}

// Old checkouts may still be needed to verify an in-progress batch or shut
// down its services. Never update, create or repoint a branch here.
func (w *workspace) verifyVersion(v *version) error {
	if v == nil || len(v.Heads) == 0 || v.ID != "preview-"+fingerprint(v.Input)[:24] {
		return errors.New("旧预览输入异常，请核对交接")
	}
	for _, id := range keys(v.Heads) {
		_, g, e := w.repo(id)
		if e != nil {
			return e
		}
		p, e := w.path("worktrees", "preview", id)
		if e != nil || g.branchName(v.Input.Branch) != nil {
			return errors.New("旧预览路径或分支异常")
		}
		if e = (transition{id, g, p, v.Input.Branch, v.Heads[id], v.Heads[id]}).verify(); e != nil {
			return e
		}
	}
	return nil
}
