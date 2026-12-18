package dm

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// The workspace directory is the stable Codex project path. Only its approved
// repository entries travel, with .git last. Never rename the root into itself.
type rootLayout struct {
	Repo    string   `json:"repo"`
	Target  string   `json:"target"`
	Entries []string `json:"entries"`
	Keep    []string `json:"keep"`
	Linked  []string `json:"linked_worktrees,omitempty" yaml:"linked_worktrees,omitempty"`
	Digest  string   `json:"digest"`
}

func (l rootLayout) moves() []move {
	var list []move
	for _, name := range l.Entries {
		if name != ".git" {
			list = append(list, move{name, l.Target + "/" + name})
		}
	}
	return list
}

// Repair only local, already verified links. A linked checkout under an
// existing management folder stays put even when the main checkout moves.
func (w *workspace) rootLinks(dir string, previous ...string) ([]string, error) {
	admin, err := within(filepath.Join(dir, ".git"), "worktrees")
	if err != nil {
		return nil, err
	}
	list, err := os.ReadDir(admin)
	if err != nil {
		return nil, optional(err)
	}
	var links []string
	for _, d := range list {
		file, e := within(admin, d.Name(), "gitdir")
		if e != nil {
			return nil, e
		}
		raw, e := os.ReadFile(file)
		if e != nil {
			return nil, e
		}
		pointer := strings.TrimRight(string(raw), "\r\n")
		if !filepath.IsAbs(pointer) || filepath.Base(pointer) != ".git" {
			return nil, errors.New("工作树指针异常或使用相对路径，先核对关联")
		}
		rel, e := filepath.Rel(w.Root, filepath.Dir(pointer))
		if e != nil {
			return nil, e
		}
		tree, e := w.path(rel)
		if e != nil {
			return nil, errors.New("关联工作树位于工作区外或路径不安全，请先单独交接")
		}
		if e = plainGitEntry(tree, false); e != nil {
			return nil, e
		}
		back, e := os.ReadFile(filepath.Join(tree, ".git"))
		if e != nil {
			return nil, e
		}
		path, ok := strings.CutPrefix(strings.TrimRight(string(back), "\r\n"), "gitdir: ")
		matches := func(root string) bool {
			want := filepath.Join(root, ".git", "worktrees", d.Name())
			return filepath.Clean(path) == want || runtime.GOOS == "windows" && strings.EqualFold(filepath.Clean(path), want)
		}
		if !ok || !filepath.IsAbs(path) || !matches(dir) && !slices.ContainsFunc(previous, matches) {
			return nil, errors.New("工作树双向指针不匹配，停止修复")
		}
		links = append(links, filepath.ToSlash(rel))
	}
	return links, nil
}

func plainGitEntry(dir string, main bool) error {
	st, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil {
		return err
	}
	if main && !st.IsDir() || !main && !st.Mode().IsRegular() || st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return errors.New("必须使用真实的 Git 主检出目录和普通工作树指针文件")
	}
	return nil
}

// Bind the plan to the index and actual dirty file contents. The journal
// contains the aggregate hash, never the diff or contents of private files.
func (l rootLayout) snapshot(g git) (string, error) {
	index, err := g.run("ls-files", "--stage", "-z")
	if err != nil {
		return "", err
	}
	for _, entry := range paths(index) {
		_, name, _ := strings.Cut(entry, "\t")
		top, _, _ := strings.Cut(name, "/")
		if strings.HasPrefix(entry, "160000 ") || slices.Contains(l.Keep, top) {
			return "", fmt.Errorf("子模块或受版本管理的保留路径 %s，先核对仓库边界", top)
		}
	}
	options := []string{"status", "--porcelain=v1", "--branch", "--no-renames", "-z", "--untracked-files=all", "--", "."}
	for _, name := range l.Keep {
		options = append(options, ":(exclude,literal)"+name)
	}
	state, err := g.run(options...)
	if err != nil {
		return "", err
	}
	var hashes []string
	for _, line := range paths(state) {
		if strings.HasPrefix(line, "## ") || len(line) < 4 || line[1] == 'D' || line[:2] == "D " {
			continue
		}
		file, e := within(g.dir, line[3:])
		if e != nil {
			return "", e
		}
		if !exists(file) {
			continue
		}
		st, e := os.Lstat(file)
		if e != nil || !st.Mode().IsRegular() {
			return "", errors.New("发现嵌套仓库或非常规改动，请明确根目录保留项")
		}
		hash, e := sumFile(file)
		if e != nil {
			return "", e
		}
		hashes = append(hashes, hash)
	}
	// The first worktree line contains the main path, which changes by design.
	trees, err := g.run("worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	_, refs, _ := strings.Cut(trees, "\x00")
	return fingerprint([]string{index, state, refs, fingerprint(hashes)}), nil
}

var rootManagement = []string{meta, ".agent", "archives", "repos", "worktrees", "references", "artifacts", ".workspace", ".worktrees"}

func reservedRootItem(name string) bool {
	return privateFolder(name) || slices.Contains(rootManagement, strings.ToLower(name))
}

func (w *workspace) planRoot(id string, c catalog, extra []string) (*rootLayout, error) {
	layout := &rootLayout{Repo: id, Target: "repos/" + id}
	dest, err := w.path(layout.Target)
	if err != nil {
		return nil, err
	}
	if exists(dest) {
		return nil, fmt.Errorf("INIT_MOVE_CONFLICT 目标 %s 已存在，保留原件，先核对路径", layout.Target)
	}
	if err = plainGitEntry(w.Root, true); err != nil {
		return nil, err
	}
	g := w.git(w.Root)
	if err = g.idle(); err != nil {
		return nil, err
	}
	if _, status, e := g.exec(nil, "config", "--get", "core.worktree"); status != 1 {
		if e != nil {
			return nil, e
		}
		return nil, errors.New("自定义 core.worktree 需要单独迁移")
	}
	active, err := w.acceptance()
	if err != nil {
		return nil, err
	}
	if active.Active != nil {
		return nil, errors.New("请等待活动验收批次释放后再整理根仓库")
	}
	layout.Linked, err = w.rootLinks(w.Root)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for _, name := range rootManagement {
		keep[name] = true
	}
	for _, rel := range layout.Linked {
		tree := w.git(filepath.Join(w.Root, rel))
		if err = tree.idle(); err != nil {
			return nil, err
		}
		common, e := tree.common()
		if e != nil || !samePath(common, filepath.Join(w.Root, ".git")) {
			return nil, errors.New("关联工作树与根仓库不匹配")
		}
		top, _, _ := strings.Cut(rel, "/")
		keep[top] = true
	}
	for _, r := range c.Repos {
		if r.Path != "." {
			top, _, _ := strings.Cut(filepath.ToSlash(r.Path), "/")
			keep[top] = true
		}
	}
	for _, r := range c.References {
		path := r.Path
		if filepath.IsAbs(path) {
			path, _ = filepath.Rel(w.Root, path)
		}
		if filepath.IsLocal(path) {
			top, _, _ := strings.Cut(filepath.ToSlash(filepath.Clean(path)), "/")
			if !portable(top) {
				return nil, errors.New("请核对外部参考路径")
			}
			keep[top] = true
		}
	}
	for _, name := range extra {
		if !portable(name) || !exists(filepath.Join(w.Root, name)) {
			return nil, errors.New("root_keep 只接受现有顶层项目名")
		}
		keep[name] = true
	}
	// A tracked docs directory belongs to the repository. A standalone
	// workspace navigation tree and a generated local entry point do not.
	tracked, err := g.run("ls-files", "-z", "--", "docs", "AGENTS.md")
	if err != nil {
		return nil, err
	}
	if !strings.Contains("\x00"+tracked, "\x00docs/") && !slices.Contains(paths(tracked), "docs") {
		keep["docs"] = true
	}
	if !slices.Contains(paths(tracked), "AGENTS.md") {
		if path, e := w.path("AGENTS.md"); e == nil {
			if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() && st.Size() == int64(len(instructions)) {
				if data, e := os.ReadFile(path); e == nil && string(data) == instructions {
					keep["AGENTS.md"] = true
				}
			}
		}
	}
	all, err := os.ReadDir(w.Root)
	if err != nil {
		return nil, err
	}
	for _, d := range all {
		name := d.Name()
		if reservedRootItem(name) {
			keep[name] = true
			continue
		}
		if keep[name] || name == ".git" {
			continue
		}
		if !portable(name) || d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || (!d.IsDir() && !d.Type().IsRegular()) {
			return nil, fmt.Errorf("根条目 %q 需要单独核对，独立仓库请登记或列入 root_keep", name)
		}
		if d.IsDir() {
			if e := inspectRootTree(filepath.Join(w.Root, name)); e != nil {
				return nil, fmt.Errorf("根条目 %q 需要单独核对，登记或列入 root_keep: %w", name, e)
			}
		}
		layout.Entries = append(layout.Entries, name)
	}
	layout.Keep = slices.Sorted(maps.Keys(keep))
	layout.Entries = append(layout.Entries, ".git")
	layout.Digest, err = layout.snapshot(g)
	return layout, err
}

// Git status cannot see an independent checkout under an ignored folder.
// Check the directory structure without reading file contents or following links.
func inspectRootTree(dir string) error {
	return filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.EqualFold(d.Name(), ".git") || d.IsDir() && privateFolder(d.Name()) {
			return errors.New("存在嵌套仓库、工作树或秘密目录")
		}
		return nil
	})
}
