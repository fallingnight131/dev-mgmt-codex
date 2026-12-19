package dm

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

//go:embed figure_gallery.html
var galleryTemplate string

type galleryLink struct {
	Name   string `json:"name" yaml:"name"`
	Path   string `json:"path" yaml:"path"`
	URL    string `json:"url" yaml:"url"`
	Image  bool   `json:"image" yaml:"image"`
	Size   int64  `json:"bytes" yaml:"bytes"`
	Inline string `json:"source_bytes,omitempty" yaml:"-"`
}
type galleryCard struct {
	figureRow
	Downloads []galleryLink `json:"downloads" yaml:"downloads"`
}

func (w *workspace) galleryReceipt(a assets, out Object) Object {
	if e := w.publishGallery(a); e != nil {
		out["gallery_warning"] = "图册视图未刷新，请检查后运行 figure gallery: " + e.Error()
	} else {
		out["gallery"] = figureDir + "/index.html"
	}
	return out
}

// Protect existing pages and edits, including collisions on old projects.
// A projection can be regenerated after a crash without hand-editing the index.
func (w *workspace) projection(name, body string) error {
	p, e := w.path(name)
	if e != nil {
		return e
	}
	stamp := func(content string) string {
		h := "dev-mgmt figures v1 " + digest([]byte(content))
		if strings.HasSuffix(name, ".yaml") {
			return "# " + h
		}
		return "<!-- " + h + " -->"
	}
	if exists(p) {
		data, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		header, prior, ok := strings.Cut(string(data), "\n")
		if !ok || header != stamp(prior) {
			return fmt.Errorf("%s 已有外部内容或人工编辑，已保留", name)
		}
		if prior == body {
			return nil
		}
	}
	return atomic(p, []byte(stamp(body)+"\n"+body))
}
func (w *workspace) galleryCards(a assets) ([]galleryCard, error) {
	list := w.figureRows(a, figureQuery{History: true})
	cards := []galleryCard{}
	remaining := int64(8 << 20)
	for _, row := range list {
		card := galleryCard{figureRow: row, Downloads: []galleryLink{}}
		for _, f := range row.Files {
			p, e := w.path(f.Path)
			if e != nil || protected(f.Path) {
				return nil, errors.New("图册文件路径无效")
			}
			rel, e := filepath.Rel(filepath.Join(w.Root, figureDir), p)
			if e != nil {
				return nil, e
			}
			u := url.URL{Path: filepath.ToSlash(rel)}
			link := galleryLink{Name: filepath.Base(f.Path), Path: f.Path, URL: u.EscapedPath(), Image: figureImage(f.Path), Size: f.Size}
			// Chromium can navigate instead of downloading a relative file:
			// URL. Embed bounded diagram sources for exact offline downloads.
			if (figureSource(f.Path) || strings.EqualFold(filepath.Ext(f.Path), ".svg")) && f.Size > 0 && f.Size <= 512<<10 && f.Size <= remaining {
				if data, err := os.ReadFile(p); err == nil && digest(data) == f.SHA {
					link.Inline = base64.StdEncoding.EncodeToString(data)
					remaining -= f.Size
				}
			}
			card.Downloads = append(card.Downloads, link)
		}
		cards = append(cards, card)
	}
	return cards, nil
}
func (w *workspace) publishGallery(a assets) error {
	if e := a.validateFigures(); e != nil {
		return e
	}
	cards, e := w.galleryCards(a)
	if e != nil {
		return e
	}
	payload, e := json.Marshal(cards)
	if e != nil {
		return e
	}
	html := strings.Replace(galleryTemplate, "<!--FIGURE_DATA-->", string(payload), 1)
	var md strings.Builder
	md.WriteString("# 项目图册\n\n[浏览缩略图、筛选和对比版本](index.html)\n\n此页由 dev-mgmt 生成。请通过图册命令更新。查看时核实版本状态和来源。\n\n")
	states := map[string]string{"draft": "草稿", "current": "当前有效", "pending": "待核实", "archived": "已归档", "stale": "已过时"}
	clean := strings.NewReplacer("[", "［", "]", "］", "<", "＜", ">", "＞", "!", "！", "`", "｀", "\\", "＼", "*", "＊", "_", "＿")
	for _, c := range cards {
		v := c.Version
		fmt.Fprintf(&md, "- %s · %s · %s · %s", clean.Replace(c.Title), a.Figures[c.ID].ref(v.Number), states[v.State], v.At[:min(10, len(v.At))])
		if c.Availability != "available" {
			md.WriteString(" · 原件不可用")
		}
		for _, d := range c.Downloads {
			if d.Image || figureSource(d.Name) {
				fmt.Fprintf(&md, " · [%s](%s)", clean.Replace(d.Name), strings.NewReplacer("(", "%28", ")", "%29").Replace(d.URL))
			}
		}
		md.WriteByte('\n')
	}
	files := map[string][]storedFile{}
	for _, x := range a.Items {
		if x.Removed == "" {
			files[x.ID] = x.Files
		}
	}
	manifest := map[string][]storedFile{}
	for _, f := range a.Figures {
		for _, v := range f.Versions {
			if x, ok := files[v.Asset]; ok {
				manifest[v.Asset] = x
			}
		}
	}
	data, e := encodeYAML(Object{"figures": a.Figures, "files": manifest})
	if e != nil {
		return e
	}
	return errors.Join(w.projection(figureDir+"/index.html", html), w.projection(figureDir+"/README.md", md.String()), w.projection(meta+"/artifacts/figures.yaml", string(data)))
}
