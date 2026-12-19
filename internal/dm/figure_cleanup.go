package dm

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Only plugin-owned numbered directories are removable. A picture that
// points at documentation, a checkout or an acceptance record is never
// permission to remove the source. Resolve inbound references again on apply.
func (w *workspace) pictureReferences(a assets) (map[string]string, error) {
	refs, e := w.artifactReferences(a)
	if e != nil {
		return nil, e
	}
	needles := map[string][]string{}
	for _, f := range a.Figures {
		for _, v := range f.Versions {
			if v.Asset == f.fileID(v.Number) {
				needles[v.Asset] = []string{strings.ToLower(f.ref(v.Number)), strings.ToLower(v.Asset), strings.ToLower(strings.TrimPrefix(f.dir(v.Number), figureDir+"/")) + "/"}
			} else if v.Asset != "" && !strings.HasPrefix(f.ID, "fig-art-") {
				refs[v.Asset] = "其他图册条目引用"
			}
		}
	}
	mark := func(source, text string) {
		if s, e := url.PathUnescape(text); e == nil {
			text = s
		}
		text = strings.ToLower(strings.ReplaceAll(text, "\\", "/"))
		for id, patterns := range needles {
			for _, key := range patterns {
				if strings.Contains(text, key) {
					refs[id] = source
					break
				}
			}
		}
	}
	for _, f := range a.Figures {
		for _, v := range f.Versions {
			mark("图片来源或关联引用", v.Source+"\n"+strings.Join(v.References, "\n"))
			for _, b := range v.Links {
				mark("原位图片引用", b.Path)
			}
			for dep := range v.Evidence {
				mark("其他图片的依据", dep)
			}
		}
	}
	for _, x := range a.Items {
		if x.Kind != "figures" {
			mark("其他成果来源", x.Source)
		}
	}
	if len(needles) == 0 {
		return refs, nil
	}
	for _, name := range []string{"docs", "README.md", "AGENTS.md", meta + "/memory", meta + "/issues", meta + "/tasks", meta + "/handovers", meta + "/acceptance"} {
		root, e := w.path(name)
		if e != nil {
			return nil, e
		}
		if !exists(root) {
			continue
		}
		e = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				return errors.New("引用范围存在链接，请先核实")
			}
			if d.IsDir() || !slices.Contains([]string{".md", ".mdx", ".txt", ".yaml", ".yml", ".json", ".html", ".rst", ".adoc"}, strings.ToLower(filepath.Ext(path))) {
				return nil
			}
			info, e := d.Info()
			if e != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
				return errors.New("文档或引用记录过大或无法核实，暂缓清理")
			}
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			mark("文档或项目记录引用 "+w.rel(path), string(b))
			return nil
		})
		if e != nil {
			return nil, e
		}
	}
	return refs, nil
}
func cleanupFigures(w *workspace, in cleanupArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	refs, e := w.pictureReferences(a)
	if e != nil {
		return nil, e
	}
	plan := cleanupPlan{Candidates: []artifact{}, Protected: map[string]string{}}
	for _, id := range keys(a.Figures) {
		f := a.Figures[id]
		if len(in.Tasks) > 0 && !slices.Contains(in.Tasks, f.Task) {
			continue
		}
		for _, v := range f.Versions {
			ref := f.ref(v.Number)
			if len(in.IDs) > 0 && !slices.Contains(in.IDs, id) && !slices.Contains(in.IDs, ref) {
				continue
			}
			x, err := a.find(v.Asset)
			if err == nil && x.Removed != "" {
				continue
			}
			switch {
			case err != nil || x.Kind != "figures" || x.ID != f.fileID(v.Number) || x.Dir != f.dir(v.Number) || x.Task != f.Task || x.Sequence != v.Number || len(x.Files) == 0:
				plan.Protected[ref] = "原位引用、未登记或非图册管理的原件"
			case v.Keep || v.Requested || x.Keep:
				plan.Protected[ref] = "长期保留"
			case v.State != "archived":
				plan.Protected[ref] = "未归档"
			case refs[v.Asset] != "":
				plan.Protected[ref] = refs[v.Asset]
			case len(f.Versions)-v.Number < w.Config.Figures.Recent:
				plan.Protected[ref] = "近期版本"
			default:
				if _, _, _, err = w.cleanupLocation(x); err != nil {
					plan.Protected[ref] = "文件变化或归属待核对"
					continue
				}
				plan.Candidates = append(plan.Candidates, x)
				for _, file := range x.Files {
					plan.Bytes += file.Size
				}
			}
		}
	}
	plan.ID = fingerprint([]any{"figure", in.Tasks, in.IDs, plan, a.Figures, w.Config.Figures})
	if !in.Confirm && in.Plan == "" {
		return plan, nil
	}
	if !in.Confirm || in.Plan != plan.ID {
		return plan, errors.New("清理计划或引用已变化，请按当前范围重新确认")
	}
	result, err := w.executeCleanup(a, plan)
	if err != nil {
		return result, err
	}
	return w.galleryReceipt(a, Object{"cleanup": result}), nil
}
