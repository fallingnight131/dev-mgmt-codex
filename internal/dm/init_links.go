package dm

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type linkException struct {
	File   string `json:"file"`
	From   string `json:"from"`
	Reason string `json:"reason"`
}

// Keep drive prefixes and quoted paths with spaces. Delimiters also split
// Compose host:container[:mode] expressions and Markdown URL fragments.
var literalLink = regexp.MustCompile(`(?:[A-Za-z]:[/\\])?[^ \t\r\n"'\x60()\[\]<>#,:;{}=]+`)
var spacedLink = regexp.MustCompile(`["'\x60(]([^\r\n"'\x60()#]* [^\r\n"'\x60()#]*)["'\x60)#]`)

// Resolve literal tokens in the old and new caller context. A path that
// travels with its caller (for example a relative Compose bind) stays intact.
func (w *workspace) suggestLink(file, token string, moves []move) (pathUpdate, bool) {
	dest := movedName(file, moves)
	text := strings.ReplaceAll(token, "\\", "/")
	if token == "" || len(token) > 1024 || strings.ContainsAny(token, "$`|;&<>*?") || safeText(token) != nil {
		return pathUpdate{}, false
	}
	absolute := filepath.IsAbs(filepath.FromSlash(text))
	for _, root := range []bool{false, true} {
		src, dst := filepath.Dir(file), filepath.Dir(dest)
		if root {
			if src == "." || absolute {
				break
			}
			src, dst = ".", "."
		}
		old := filepath.ToSlash(filepath.Clean(filepath.Join(src, filepath.FromSlash(text))))
		if absolute {
			path, e := filepath.Rel(w.Root, filepath.FromSlash(text))
			if e != nil {
				break
			}
			old = filepath.ToSlash(path)
		}
		next := movedName(old, moves)
		if old == next && src == dst || !filepath.IsLocal(old) || old == "." {
			continue
		}
		target, err := filepath.Rel(dst, filepath.FromSlash(next))
		if err != nil {
			continue
		}
		if absolute {
			target = filepath.Join(w.Root, next)
		}
		target = filepath.ToSlash(target)
		if strings.HasPrefix(text, "./") && !strings.HasPrefix(target, "../") {
			target = "./" + target
		}
		if strings.HasSuffix(text, "/") {
			target += "/"
		}
		if strings.Contains(token, "\\") {
			target = strings.ReplaceAll(target, "/", "\\")
		}
		if target == token {
			return pathUpdate{}, false
		}
		item := pathUpdate{File: file, From: token, To: target, Count: 1, WorkspaceRelative: root}
		if _, e := w.checkLink(item, dest, moves); e == nil {
			return item, true
		}
	}
	return pathUpdate{}, false
}

// Scan only on an explicit move plan, never during status or daily hooks.
// The report returns literal file paths and counts, not lines or file data.
func (w *workspace) suggestLinks(a initArgs, p *initReview) error {
	info := &p.Inspection
	const maxFiles = 256
	const maxBytes = 8 << 20
	counts := map[pathUpdate]int{}
	files, total, visited := 0, int64(0), 0
	limited := false
	seen := map[string]bool{}
	for _, base := range []string{".", meta + "/operations/scripts", meta + "/operations/runbooks"} {
		dir := w.Root
		if base != "." {
			var err error
			dir, err = w.path(base)
			if err != nil || !exists(dir) {
				continue
			}
		}
		_ = filepath.WalkDir(dir, func(file string, d fs.DirEntry, e error) error {
			rel := w.rel(file)
			visited++
			if visited > 4096 || files >= maxFiles || total >= maxBytes || len(counts) >= 256 {
				limited = true
				return fs.SkipAll
			}
			if e != nil || d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				limited = true
				return nil
			}
			if rel == "." {
				return nil
			}
			rest := strings.TrimPrefix(rel, base+"/")
			if protected(rest) || privateFolder(rest) || safeText(rest) != nil || dataClass(d.Name()) != "" {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if strings.Count(rest, "/") >= 5 || exists(filepath.Join(file, ".git")) ||
					slices.Contains([]string{"archives", "worktrees", ".worktrees", "references", "repos", "artifacts", ".codex", "vendor", "build", "volumes", "data", ".cache"}, strings.ToLower(d.Name())) {
					return fs.SkipDir
				}
				return nil
			}
			if !linkExtension(rel) || !d.Type().IsRegular() || seen[rel] {
				return nil
			}
			seen[rel] = true
			files++
			st, err := d.Info()
			if err != nil || st.Size() > 512<<10 || total+st.Size() > maxBytes {
				limited = true
				return nil
			}
			total += st.Size()
			raw, _, err := w.readLinkFile(rel)
			if err != nil {
				info.Manual = append(info.Manual, rel)
				return nil
			}
			text := string(raw)
			tokens := literalLink.FindAllString(text, 4097)
			if len(tokens) > 4096 {
				limited = true
				tokens = tokens[:4096]
			}
			for _, m := range spacedLink.FindAllStringSubmatch(text, 256) {
				tokens = append(tokens, m[1])
			}
			for _, token := range tokens {
				if !strings.ContainsAny(token, "./\\") && !slices.ContainsFunc(a.Moves, func(m move) bool { return token == m.From }) {
					continue
				}
				if slices.ContainsFunc(a.PathUpdates, func(u pathUpdate) bool { return u.File == rel && u.From == token }) {
					continue
				}
				if item, ok := w.suggestLink(rel, token, a.Moves); ok {
					counts[item]++
					if len(counts) >= 256 {
						limited = true
						return fs.SkipAll
					}
				}
			}
			return nil
		})
		if limited && (visited > 4096 || len(counts) >= 256) {
			break
		}
	}
	if limited {
		info.Manual = append(info.Manual, "扫描范围有限，请人工补查超限、链接、二进制和动态路径")
	}
	excluded := 0
	for item, n := range counts {
		if slices.ContainsFunc(a.KeepLinks, func(v linkException) bool {
			return v.File == item.File && v.From == item.From && strings.TrimSpace(v.Reason) != "" && safeObject(v) == nil
		}) {
			excluded++
			continue
		}
		item.Count = n
		info.Links = append(info.Links, item)
	}
	slices.SortFunc(info.Links, func(a, b pathUpdate) int {
		if a.File != b.File {
			return strings.Compare(a.File, b.File)
		}
		return strings.Compare(a.From, b.From)
	})
	if excluded != len(a.KeepLinks) {
		return errors.New("keep_links 只能逐项说明本次识别且无需修改的引用")
	}
	if excluded > 0 {
		p.Questions = append(p.Questions, initQuestion{ID: "paths:keep", Subject: "核对确属历史示例等例外后保留指定引用？", Options: []string{"replan", "keep"}})
	}
	return nil
}
