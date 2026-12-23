package dm

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const conventionsFile = "conventions.yaml"

// Store paths and digests, never a second copy of team instructions. A path
// inside a registered repo is resolved against the task checkout by the agent.
type conventionIndex struct {
	Mode      string                  `json:"mode"`
	Sources   map[string]string       `json:"sources"`
	Extra     []string                `json:"rules,omitempty" yaml:"rules,omitempty"`
	Decisions map[string]initDecision `json:"decisions"`
}

type initDecision struct {
	Question initQuestion `json:"question"`
	Value    string       `json:"value"`
}

type initQuestion struct {
	ID      string   `json:"id"`
	Subject string   `json:"subject"`
	Repo    string   `json:"repo,omitempty" yaml:"repo,omitempty"`
	Setting string   `json:"setting,omitempty" yaml:"setting,omitempty"`
	Sources []string `json:"sources,omitempty" yaml:"sources,omitempty"`
	Options []string `json:"options"`
}

func (w *workspace) conventions() (conventionIndex, error) {
	var c conventionIndex
	if err := optional(w.read(conventionsFile, &c)); err != nil {
		return c, err
	}
	if c.Decisions == nil {
		c.Decisions = map[string]initDecision{}
	}
	return c, nil
}

func privateFolder(rel string) bool {
	for _, name := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.EqualFold(name, "secrets") || strings.EqualFold(name, ".secrets") {
			return true
		}
	}
	return false
}

func guideName(rel string) bool {
	name := strings.ToLower(filepath.Base(rel))
	switch name {
	case "agents.md", "agents.override.md", "contributing.md", "architecture.md", "development.md", "开发规范.md", "编码规范.md", "架构设计.md":
		return true
	case "readme.md":
		return strings.Count(rel, "/") <= 2
	}
	return false
}

// Limit discovery to likely guides. Explicit additions can name deeper files
// without traversing an entire dependency tree, external link or runtime cache.
func (w *workspace) guideSources(extra []string) (map[string]string, error) {
	paths := map[string]string{}
	err := filepath.WalkDir(w.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == w.Root {
			return nil
		}
		rel := w.rel(p)
		skip := privateFolder(rel) || protected(rel) || d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0
		if d.IsDir() {
			if skip || dataClass(d.Name()) != "" && !exists(filepath.Join(p, ".git")) || slices.Contains([]string{".worktrees", "archives"}, strings.ToLower(rel)) || strings.Count(rel, "/") >= 6 || slices.Contains([]string{".codex", ".workspace", "worktrees", "references", "artifacts", "build", "vendor", ".cache"}, strings.ToLower(d.Name())) {
				return fs.SkipDir
			}
			return nil
		}
		if !skip && d.Type().IsRegular() && guideName(rel) {
			paths[rel] = ""
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, rel := range extra {
		if privateFolder(rel) || protected(rel) || !strings.EqualFold(filepath.Ext(rel), ".md") || strings.Contains(rel, `\`) {
			return nil, fmt.Errorf("规范索引只接受工作区内的 Markdown 文件 %q", rel)
		}
		paths[rel] = ""
	}
	for rel := range paths {
		p, e := w.path(rel)
		if e != nil {
			return nil, e
		}
		st, e := os.Lstat(p)
		if errors.Is(e, fs.ErrNotExist) {
			delete(paths, rel)
			continue
		}
		if e != nil || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("无法核实规范文件 %s", rel)
		}
		paths[rel], e = sumFile(p)
		if e != nil {
			return nil, e
		}
	}
	return paths, nil
}

func changedSources(before, after map[string]string) []string {
	var changed []string
	for name, hash := range before {
		if after[name] != hash {
			changed = append(changed, name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	return changed
}

func affected(q initQuestion, changed []string) bool {
	for _, name := range q.Sources {
		if slices.Contains(changed, name) {
			return true
		}
	}
	return false
}

// Missing sources remain visible to the operator, but stale decisions must
// not be presented to other sessions as current project conventions.
func (w *workspace) conventionStatus() (Object, error) {
	c, err := w.conventions()
	if err != nil {
		return nil, err
	}
	if c.Mode == "" {
		return Object{"indexed": false}, nil
	}
	now, err := w.guideSources(c.Extra)
	if err != nil {
		return nil, err
	}
	changed := changedSources(c.Sources, now)
	var pending []string
	for key, d := range c.Decisions {
		if affected(d.Question, changed) {
			pending = append(pending, key)
			delete(c.Decisions, key)
		}
	}
	slices.Sort(pending)
	return Object{"indexed": true, "mode": c.Mode, "paths": slices.Sorted(maps.Keys(now)), "changed": changed, "pending": pending, "decisions": c.Decisions}, nil
}

func movedName(name string, moves []move) string {
	for _, m := range moves {
		if name == m.From || strings.HasPrefix(name, m.From+"/") {
			return m.To + strings.TrimPrefix(name, m.From)
		}
	}
	return name
}

func (c *conventionIndex) remap(moves []move) {
	for i, name := range c.Extra {
		c.Extra[i] = movedName(name, moves)
	}
	for _, d := range c.Decisions {
		for i, name := range d.Question.Sources {
			d.Question.Sources[i] = movedName(name, moves)
		}
	}
	// A move may change the depth of a guide. Keep nonstandard paths in the
	// index even when automatic discovery would no longer find them.
	for name := range c.Sources {
		if to := movedName(name, moves); to != name && !protected(to) && !slices.Contains(c.Extra, to) {
			c.Extra = append(c.Extra, to)
		}
	}
	slices.Sort(c.Extra)
	mapped := map[string]string{}
	for path, hash := range c.Sources {
		if name := movedName(path, moves); !protected(name) {
			mapped[name] = hash
		}
	}
	c.Sources = mapped
}

func (w *workspace) saveConventions(c conventionIndex, moves []move) error {
	c.remap(moves)
	current, err := w.guideSources(c.Extra)
	if err != nil {
		return err
	}
	// If a branch switch revealed different rules, keep the reviewed digest.
	// status must flag the new text before a decision can be reused.
	for name, hash := range c.Sources {
		current[name] = hash
	}
	c.Sources = current
	return w.save(conventionsFile, c)
}
