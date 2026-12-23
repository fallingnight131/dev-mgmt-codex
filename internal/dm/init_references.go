package dm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// A rewrite is a literal path in a specific workspace document or script.
// Both spellings must resolve to the same item under the reviewed move map.
type pathUpdate struct {
	File              string `json:"file"`
	From              string `json:"from"`
	To                string `json:"to"`
	Count             int    `json:"count"`
	WorkspaceRelative bool   `json:"workspace_relative,omitempty"`
}
type reviewedFile struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
	data   []byte
}

func moveTarget(name string) bool {
	if privateFolder(name) {
		return false
	}
	if localTarget(name) {
		return true
	}
	if rest, ok := strings.CutPrefix(name, meta+"/operations/"); ok {
		return (strings.HasPrefix(rest, "scripts/") || strings.HasPrefix(rest, "runbooks/")) && !protected(rest)
	}
	top, _, ok := strings.Cut(name, "/")
	return ok && slices.Contains([]string{"repos", "references", "docs", "artifacts"}, top) && !protected(name)
}

// After relocating the main checkout, only the remaining workspace files
// may need repairs. Never replay the move or redirect a reused source name.
func (w *workspace) relocatedPaths(ch rootChange, j journal, c catalog) ([]move, error) {
	l := ch.Layout
	if ch.State != "verified" || valid(l.Repo) != nil || l.Target != "repos/"+l.Repo ||
		j.Moves[". -> "+l.Target] != "verified" || c.Repos[l.Repo].Path != l.Target {
		return nil, errors.New("路径更新需要普通迁移清单或已核实的根仓库迁移记录")
	}
	var list []move
	for _, m := range l.moves() {
		if !portable(m.From) || reservedRootItem(m.From) || slices.Contains(l.Keep, m.From) {
			return nil, errors.New("请核对根仓库迁移映射")
		}
		if !exists(filepath.Join(w.Root, m.From)) {
			list = append(list, m)
		}
	}
	return list, nil
}

func (w *workspace) referencePath(base, text string) (string, error) {
	if text == "" || strings.ContainsAny(text, "\r\n\x00") {
		return "", errors.New("路径引用不能为空或跨行")
	}
	path := filepath.FromSlash(strings.ReplaceAll(text, `\`, "/"))
	if !filepath.IsAbs(path) {
		path = filepath.Join(w.Root, base, path)
	}
	rel, e := filepath.Rel(w.Root, path)
	if e != nil || privateFolder(rel) || protected(rel) && !moveTarget(filepath.ToSlash(rel)) {
		return "", errors.New("引用超出已确认的普通资料范围")
	}
	if _, e = w.path(rel); e != nil {
		return "", e
	}
	return filepath.ToSlash(rel), nil
}

func (w *workspace) checkLink(item pathUpdate, dest string, moves []move) (string, error) {
	before, after := filepath.Dir(item.File), filepath.Dir(dest)
	if item.WorkspaceRelative {
		before, after = ".", "."
	}
	old, e := w.referencePath(before, item.From)
	if e != nil {
		return "", e
	}
	next, e := w.referencePath(after, item.To)
	if e != nil {
		return "", e
	}
	if movedName(old, moves) != next || (old == next && before == after) || item.From == item.To || item.Count <= 0 {
		return "", errors.New("引用改写必须对应本次迁移，目标及匹配数需要核实")
	}
	if !exists(filepath.Join(w.Root, old)) && !exists(filepath.Join(w.Root, next)) {
		return "", errors.New("引用目标不存在")
	}
	return next, nil
}

func linkExtension(name string) bool {
	return slices.Contains([]string{".md", ".txt", ".yaml", ".yml", ".toml", ".json", ".ini", ".ps1", ".sh", ".py", ".js", ".ts", ".cmd", ".bat"}, strings.ToLower(filepath.Ext(name)))
}

func (w *workspace) readLinkFile(name string) ([]byte, os.FileMode, error) {
	if privateFolder(name) || protected(name) && !moveTarget(name) || strings.Contains(name, `\`) || !linkExtension(name) {
		return nil, 0, errors.New("仅允许普通工作区文档、脚本与配置中的路径更新")
	}
	p, e := w.path(name)
	if e != nil {
		return nil, 0, e
	}
	for dir := filepath.Dir(p); ; dir = filepath.Dir(dir) {
		if exists(filepath.Join(dir, ".git")) {
			return nil, 0, errors.New("业务仓库内引用通过单独的开发任务修改")
		}
		if dir == w.Root {
			break
		}
	}
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
		return nil, 0, errors.New("引用来源必须是小于等于 8 MiB 的普通文件")
	}
	data, e := os.ReadFile(p)
	if e != nil {
		return nil, 0, e
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || secret.Match(data) {
		return nil, 0, errors.New("跳过二进制或疑似含秘密的引用来源")
	}
	return data, st.Mode().Perm(), nil
}

// Reject substring matches inside a longer path. Carry the original bytes
// through a single non-recursive replacement, including the BOM and CRLF.
func replaceLinks(data []byte, items []pathUpdate) ([]byte, error) {
	var pairs []string
	for _, item := range items {
		if item.From == "" || item.To == "" || strings.ContainsAny(item.To+item.From, "$`\"'|;&<>") {
			return nil, errors.New("仅支持无插值、无命令的字面路径")
		}
		const delimiters = " \t\r\n\"'`()[]<>#,:;{}="
		n := 0
		for pos := 0; pos < len(data); {
			i := bytes.Index(data[pos:], []byte(item.From))
			if i < 0 {
				break
			}
			start := pos + i
			pos = start + len(item.From)
			if start > 0 && !strings.ContainsRune(delimiters, rune(data[start-1])) || pos < len(data) && !strings.ContainsRune(delimiters, rune(data[pos])) {
				return nil, errors.New("引用边界不明确，请核对完整路径")
			}
			n++
		}
		if n != item.Count {
			return nil, fmt.Errorf("引用匹配数变更，需要 %d，实际 %d", item.Count, n)
		}
		for i := 0; i < len(pairs); i += 2 {
			if strings.Contains(pairs[i], item.From) || strings.Contains(item.From, pairs[i]) {
				return nil, errors.New("同一文件的路径替换项重叠")
			}
		}
		pairs = append(pairs, item.From, item.To)
	}
	return []byte(strings.NewReplacer(pairs...).Replace(string(data))), nil
}

// A valid filesystem path can still break a quoted configuration value.
// Reject malformed output before any move or rewrite begins.
func validLinkConfig(name string, data []byte) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json":
		return json.Valid(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	case ".yaml", ".yml":
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var doc yaml.Node
			if err := decoder.Decode(&doc); err != nil {
				return errors.Is(err, io.EOF)
			}
		}
	}
	return true
}

func (w *workspace) reviewUpdates(items []pathUpdate, moves []move, j journal) (map[string]reviewedFile, error) {
	grouped := map[string][]pathUpdate{}
	for _, item := range items {
		if strings.HasPrefix(strings.ToLower(item.File), meta+"/local/") {
			return nil, errors.New("禁止修改本机存储中的既有文件")
		}
		if safeObject(item) != nil {
			return nil, errors.New("路径更新中含敏感信息")
		}
		dest := movedName(item.File, moves)
		if _, e := w.checkLink(item, dest, moves); e != nil {
			return nil, e
		}
		grouped[item.File] = append(grouped[item.File], item)
	}
	out := map[string]reviewedFile{}
	for file, edits := range grouped {
		dest := movedName(file, moves)
		real := file
		if dest != file && !exists(filepath.Join(w.Root, file)) {
			real = dest
		}
		data, _, e := w.readLinkFile(real)
		if e != nil {
			return nil, e
		}
		if previous := j.Updates[dest]; previous != "" && previous == fingerprint([]any{edits, digest(data)}) {
			continue
		}
		revised, e := replaceLinks(data, edits)
		if e != nil {
			return nil, fmt.Errorf("%s: %w", file, e)
		}
		if !validLinkConfig(dest, revised) {
			return nil, fmt.Errorf("%s 更新后配置语法无效，请核对路径转义", file)
		}
		for _, prev := range out {
			if strings.EqualFold(prev.Path, dest) {
				return nil, errors.New("同一个文件存在多种路径，请合并引用清单")
			}
		}
		out[file] = reviewedFile{Path: dest, Before: digest(data), After: digest(revised), data: revised}
	}
	return out, nil
}

func (w *workspace) applyUpdates(items []pathUpdate, p initReview, j *journal) error {
	if len(items) == 0 {
		return nil
	}
	checked := map[string][]pathUpdate{}
	for _, item := range items {
		target, e := w.checkLink(item, movedName(item.File, p.LinkMoves), p.LinkMoves)
		if e != nil {
			return e
		}
		if !exists(filepath.Join(w.Root, target)) {
			return errors.New("未找到迁移后的引用目标")
		}
		checked[item.File] = append(checked[item.File], item)
	}
	for _, m := range p.LinkMoves {
		if exists(filepath.Join(w.Root, m.From)) {
			return errors.New("STALE_PLAN 原路径已被重新占用，停止修改引用")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Updates)) {
		f := p.Updates[name]
		raw, mode, e := w.readLinkFile(f.Path)
		if e != nil {
			return e
		}
		if digest(raw) != f.Before {
			return errors.New("STALE_PLAN 引用源文件已变化，保留当前文件")
		}
		path := filepath.Join(w.Root, f.Path)
		j.Updates[f.Path] = fingerprint([]any{checked[name], f.After})
		if e = w.save(journalFile, j); e != nil {
			return e
		}
		if e = replaceFile(path, f.data, func(tmp string) error {
			if err := os.Chmod(tmp, mode); err != nil {
				return err
			}
			// The journal write and file sync may have taken time. An editor
			// can update a document without taking the CLI's workspace lock.
			latest, perm, err := w.readLinkFile(f.Path)
			if err != nil || perm != mode || digest(latest) != f.Before {
				return errors.New("STALE_PLAN 写入期间引用文件发生变化，保留当前内容")
			}
			return nil
		}); e != nil {
			return e
		}
		if hash, e := sumFile(path); e != nil || hash != f.After {
			return errors.New("更新后的引用文件校验失败")
		}
		if _, ok := p.Index.Sources[name]; ok {
			p.Index.Sources[name] = f.After
		}
	}
	return nil
}
