package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
)

type snapshot struct {
	Head     string   `json:"head"`
	Tree     string   `json:"tree"`
	Commit   string   `json:"commit"`
	Files    []string `json:"files,omitempty"`
	Excluded []string `json:"excluded,omitempty"`
}

type fileScope struct {
	Files   []string `json:"files"`
	Exclude []string `json:"exclude"`
}
type changeList struct {
	Repos map[string]fileScope `json:"repositories" yaml:"repositories"`
}

func (g git) tempCommit(tree string, parents ...string) (string, error) {
	args := []string{"commit-tree", tree}
	for _, p := range parents {
		if p != "" {
			args = append(args, "-p", p)
		}
	}
	out, _, err := g.exec([]byte("dev-mgmt: local preview only\n"), args...)
	return strings.TrimSpace(string(out)), err
}
func (g git) emptyBase() (string, error) {
	const ref = "refs/dev-mgmt/empty-base"
	sha, err := g.rev(ref)
	if err != nil || sha != "" {
		return sha, err
	}
	tree, err := g.run("mktree")
	if err != nil {
		return "", err
	}
	commit, err := g.tempCommit(tree)
	if err != nil {
		return "", err
	}
	_, err = g.run("update-ref", ref, commit, "")
	return commit, err
}

func (g git) sources(head string, excluded []string) (map[string]string, []string, error) {
	return g.selectedSources(head, excluded, nil)
}

// Limit content checks to the files explicitly chosen for a handoff. A
// separate local change may be sensitive and must not enter this snapshot.
func (g git) selectedSources(head string, excluded, selected []string) (map[string]string, []string, error) {
	diff, err := g.run("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", head)
	if err != nil {
		return nil, nil, err
	}
	untracked, err := g.run("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, nil, err
	}
	names := append(paths(diff), paths(untracked)...)
	sort.Strings(names)
	state := map[string]string{}
	var ignored []string
	for _, name := range slices.Compact(names) {
		if selected != nil && !slices.Contains(selected, name) {
			continue
		}
		if protected(name) || slices.Contains(excluded, name) {
			ignored = append(ignored, name)
			continue
		}
		p, e := within(g.dir, name)
		if e != nil {
			return nil, nil, e
		}
		if !exists(p) {
			state[name] = "deleted"
			continue
		}
		if err := inspectContent(p); err != nil {
			return nil, nil, err
		}
		h, e := sumFile(p)
		if e != nil {
			return nil, nil, e
		}
		state[name] = h
	}
	return state, ignored, nil
}

func keys[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}
func (w *workspace) snapshot(t task, id string, exclude []string) (snapshot, error) {
	g, err := w.checkout(t, id, false)
	if err != nil {
		return snapshot{}, err
	}
	if err = g.idle(); err != nil {
		return snapshot{}, err
	}
	who, err := w.person(id, "")
	if err != nil {
		return snapshot{}, err
	}
	g = g.as(who)
	head, err := g.rev("HEAD")
	if err != nil {
		return snapshot{}, err
	}
	parent := head
	if parent == "" {
		parent, err = g.emptyBase()
		if err != nil {
			return snapshot{}, err
		}
	}
	tree, err := g.run("rev-parse", parent+"^{tree}")
	if err != nil {
		return snapshot{}, err
	}
	result := snapshot{Head: head, Tree: tree, Commit: parent}
	if w.Config.Preview.Uncommitted {
		files, ignored, e := g.sources(parent, exclude)
		if e != nil {
			return result, e
		}
		result.Files = keys(files)
		result.Excluded = ignored
		if len(files) > 0 {
			// Do not copy or modify .git/index. Rebuild from the committed tree
			// and the complete current filesystem, including manual edits.
			idx, e := w.db("cache", token()+".index")
			if e != nil {
				return result, e
			}
			defer os.Remove(idx)
			temp := g.withIndex(idx)
			if _, e = temp.run("read-tree", parent); e != nil {
				return result, e
			}
			list := strings.Join(result.Files, "\x00") + "\x00"
			if _, _, e = temp.exec([]byte(list), "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul"); e != nil {
				return result, e
			}
			result.Tree, e = temp.run("write-tree")
			if e != nil {
				return result, e
			}
			second, _, e := g.sources(parent, exclude)
			if e != nil {
				return result, e
			}
			if fingerprint(files) != fingerprint(second) {
				return result, errors.New("SNAPSHOT_CHANGED 用户正在保存，请重试")
			}
		}
	}
	current, e := g.rev("HEAD")
	if e != nil || current != head {
		return result, errors.New("SNAPSHOT_CHANGED 分支已变动")
	}
	ref := "refs/dev-mgmt/snapshots/" + t.ID
	if result.Tree != tree {
		old, e := g.rev(ref)
		if e != nil {
			return result, e
		}
		if old != "" {
			info, e := g.run("show", "-s", "--format=%T %P", old)
			if e != nil {
				return result, e
			}
			if info == result.Tree+" "+parent {
				result.Commit = old
				return result, nil
			}
		}
		result.Commit, e = g.tempCommit(result.Tree, parent)
		if e != nil {
			return result, e
		}
	}
	if _, e = g.run("update-ref", ref, result.Commit); e != nil {
		return result, e
	}
	return result, nil
}

func (w *workspace) snapshotTask(t task) (map[string]snapshot, error) {
	var list changeList
	name := "tasks/" + t.ID + "/changes.yaml"
	if e := optional(w.read(name, &list)); e != nil {
		return nil, e
	}
	if list.Repos == nil {
		list.Repos = map[string]fileScope{}
	}
	snaps := map[string]snapshot{}
	for _, id := range keys(t.Repos) {
		scope := list.Repos[id]
		snap, e := w.snapshot(t, id, scope.Exclude)
		if e != nil {
			return nil, fmt.Errorf("%s/%s: %w", t.ID, id, e)
		}
		scope.Files = snap.Files
		list.Repos[id] = scope
		snaps[id] = snap
	}
	return snaps, w.save(name, list)
}
func snapshotTask(w *workspace, a byID) (any, error) {
	t, err := w.task(a.ID)
	if err != nil {
		return nil, err
	}
	return w.snapshotTask(t)
}
