package dm

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type figureInput struct {
	ID          string   `json:"id" yaml:"id"`
	Revision    int      `json:"revision" yaml:"revision"`
	Title       string   `json:"title" yaml:"title"`
	Category    string   `json:"category" yaml:"category"`
	Task        string   `json:"task" yaml:"task"`
	Aliases     []string `json:"aliases" yaml:"aliases"`
	Tags        []string `json:"tags" yaml:"tags"`
	Source      string   `json:"source" yaml:"source"`
	Format      string   `json:"source_type" yaml:"source_type"`
	Description string   `json:"description" yaml:"description"`
	Origin      string   `json:"origin" yaml:"origin"`
	Session     string   `json:"session" yaml:"session"`
	Turn        string   `json:"turn" yaml:"turn"`
	At          string   `json:"created_at" yaml:"created_at"`
	Repo        string   `json:"repo" yaml:"repo"`
	Branch      string   `json:"branch" yaml:"branch"`
	Commit      string   `json:"commit" yaml:"commit"`
	Snapshot    string   `json:"snapshot" yaml:"snapshot"`
	BasedOn     int      `json:"based_on" yaml:"based_on"`
	Evidence    []string `json:"evidence" yaml:"evidence"`
	Memory      []string `json:"memory" yaml:"memory"`
	References  []string `json:"references" yaml:"references"`
	Files       []string `json:"files" yaml:"files"`
	Link        bool     `json:"link" yaml:"link"`
	Asset       string   `json:"artifact" yaml:"artifact"`
	Capture     string   `json:"capture" yaml:"capture"`
	Keep        bool     `json:"keep" yaml:"keep"`
	Requested   bool     `json:"user_requested" yaml:"user_requested"`
	Exploratory bool     `json:"exploratory" yaml:"exploratory"`
	Reviewed    bool     `json:"reviewed" yaml:"reviewed"`
}

// Ordinary artifact saves already reviewed by the author participate without
// a second copy. An automatically indexed screenshot never promotes itself.
func (w *workspace) indexPictures(a *assets, x artifact) bool {
	if x.Kind == "figures" || valid(w.Actor) != nil || !slices.ContainsFunc(x.Files, func(b storedFile) bool { return figureImage(b.Path) || figureSource(b.Path) }) || a.validateFigures() != nil {
		return false
	}
	id := "fig-art-" + fingerprint([]string{x.Kind, x.Task, x.Scene})[:16]
	f := a.Figures[id]
	if f == nil {
		f = &figure{ID: id, Title: folderName(x.Scene), Category: x.Kind, Task: x.Task}
		a.Figures[id] = f
	}
	origin := "original"
	if !slices.ContainsFunc(x.Files, func(b storedFile) bool { return figureImage(b.Path) }) {
		origin = "source_only"
	}
	f.Versions = append(f.Versions, &edition{Number: len(f.Versions) + 1, State: "draft", Format: figureFormat(x.Files), Origin: origin, Asset: x.ID, Session: w.Actor, At: x.At, Source: x.Source, Keep: x.Keep})
	f.Revision++
	return true
}

func (w *workspace) prepareEdition(in figureInput, n int) (*edition, error) {
	v := &edition{Number: n, State: "draft", Origin: in.Origin, At: in.At, Session: in.Session, Turn: in.Turn, Repo: in.Repo, Branch: in.Branch, Commit: in.Commit, Snapshot: in.Snapshot, Source: in.Source, Description: in.Description, BasedOn: in.BasedOn, References: in.References, Keep: in.Keep || in.Requested, Requested: in.Requested, Exploratory: in.Exploratory, Capture: in.Capture}
	if v.Session == "" {
		v.Session = w.Actor
	}
	if v.At == "" {
		v.At = now()
	}
	if v.Origin == "" {
		v.Origin = "original"
	}
	at, e := time.Parse(time.RFC3339Nano, v.At)
	if e != nil || valid(v.Session) != nil || v.Turn != "" && valid(v.Turn) != nil || v.BasedOn < 0 || v.BasedOn >= n ||
		!slices.Contains([]string{"original", "source_only", "reconstructed", "missing"}, v.Origin) {
		return nil, errors.New("请核对来源、生成时间、会话、轮次与源版本")
	}
	v.At = at.UTC().Format(time.RFC3339Nano)
	if v.Origin == "missing" {
		v.State = "pending"
	}
	if v.Repo != "" && in.Task != "" && v.Commit == "" && v.Session == w.Actor && in.At == "" {
		t, err := w.task(in.Task)
		if err != nil || t.Repos[v.Repo] == nil {
			return nil, errors.New("该任务未登记此仓库")
		}
		g, err := w.checkout(t, v.Repo, false)
		if err != nil {
			return nil, err
		}
		v.Branch = t.Repos[v.Repo].Branch
		v.Commit, e = g.rev("HEAD")
		if e != nil {
			return nil, e
		}
		if v.Snapshot == "" {
			v.Snapshot, e = rotationTree(g)
			if e != nil {
				return nil, e
			}
		}
	}
	v.Evidence, v.Memory, e = w.figureBasis(in.Evidence, in.Memory)
	return v, e
}

func (w *workspace) figureInputs(in figureInput, captured string) ([]storedFile, []string, error) {
	var files []storedFile
	var sources []string
	names := map[string]bool{}
	paths := slices.Clone(in.Files)
	if captured != "" {
		paths = append(paths, captured)
	}
	for _, path := range paths {
		path = filepath.ToSlash(path)
		if protectedPicture(path) && path != captured || in.Link && !strings.HasPrefix(path, "docs/") && !strings.HasPrefix(path, "repos/") && !strings.HasPrefix(path, "references/") && !strings.HasPrefix(path, "artifacts/") {
			return nil, nil, errors.New("禁止收录受保护文件，原位引用只限稳定目录")
		}
		p, e := w.path(path)
		if e != nil {
			return nil, nil, e
		}
		name := strings.ToLower(filepath.Base(p))
		if names[name] {
			return nil, nil, errors.New("同版文件名重复")
		}
		names[name] = true
		if e = inspectContent(p); e != nil {
			return nil, nil, e
		}
		data, e := os.Stat(p)
		if e != nil {
			return nil, nil, e
		}
		h, e := sumFile(p)
		if e != nil {
			return nil, nil, e
		}
		sources = append(sources, p)
		files = append(files, storedFile{path, h, data.Size()})
	}
	return files, sources, nil
}

func sameFigureFiles(a, b []storedFile) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	hashes := func(files []storedFile) []string {
		var list []string
		for _, f := range files {
			list = append(list, f.SHA+strings.ToLower(filepath.Ext(f.Path)))
		}
		slices.Sort(list)
		return list
	}
	return slices.Equal(hashes(a), hashes(b))
}

func saveFigure(w *workspace, in figureInput) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if !in.Reviewed || !allPresent(in.Title, in.Source) || !validFigureTitle(in.Title) || len(in.Files) > 100 || safeObject(in) != nil || in.Asset != "" && (len(in.Files) > 0 || in.Link || in.Capture != "") || in.Link && in.Capture != "" {
		return nil, errors.New("需核实名称、脱敏来源及唯一文件入口，核对内容后传 reviewed=true")
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	captured := ""
	if in.Capture != "" {
		captured, e = w.captureSource(&in)
		if e != nil {
			return nil, e
		}
	}
	if in.Session != "" && in.Session != w.Actor && in.Capture == "" && w.require("primary") != nil {
		return nil, errors.New("其他会话的历史只能由主会话补录")
	}
	if in.ID == "" {
		in.ID = "fig-" + fingerprint([]string{in.Task, in.Title, in.Session, in.Turn, in.Capture, w.Actor})[:16]
	}
	if valid(in.ID) != nil || len(in.ID) > 80 || strings.HasPrefix(strings.ToLower(in.ID), "fig-art-") {
		return nil, errors.New("图片编号无效或已保留")
	}
	f := a.Figures[in.ID]
	if f == nil {
		if in.Category == "" {
			in.Category = "diagram"
		}
		f = &figure{ID: in.ID, Title: in.Title, Task: in.Task, Category: in.Category, Aliases: in.Aliases, Tags: in.Tags}
		a.Figures[f.ID] = f
	} else {
		if in.Task == "" {
			in.Task = f.Task
		}
		if f.Title != in.Title || f.Task != in.Task || in.Category != "" && in.Category != f.Category {
			return nil, errors.New("请沿用原图名称、类型和任务，或另建图片编号")
		}
	}
	if e = w.figureOwner(f.Task); e != nil {
		return nil, e
	}
	// The caller's revision refers to the last persisted entry. Refresh old
	// versions under the same lock before adding a revision.
	if in.Revision != f.Revision && len(f.Versions) == 0 {
		return nil, errors.New("新图的 revision 必须为 0")
	}
	v, e := w.prepareEdition(in, len(f.Versions)+1)
	if e != nil {
		return nil, e
	}
	files, sources, e := w.figureInputs(in, captured)
	if e != nil {
		return nil, e
	}
	if in.Asset != "" {
		x, err := w.asset(in.Asset)
		if err != nil || x.Task != in.Task {
			return nil, errors.New("成果不可用或任务不符")
		}
		files = x.Files
		v.Asset = in.Asset
	}
	v.Format = in.Format
	if v.Format == "" {
		v.Format = figureFormat(files)
	}
	if valid(v.Format) != nil {
		return nil, errors.New("无效图片来源类型")
	}
	if v.Origin == "missing" {
		if len(files) > 0 || in.Description == "" {
			return nil, errors.New("未找回原件时只能登记线索和说明")
		}
	} else {
		image := false
		source := false
		for _, b := range files {
			image = image || figureImage(b.Path)
			source = source || figureSource(b.Path)
		}
		if !image && !source {
			return nil, errors.New("需要至少一张图片或可识别的图形源码")
		}
		if !image && v.Origin == "reconstructed" || image && v.Origin == "source_only" {
			return nil, errors.New("请核对原件、重新渲染和仅源码标记")
		}
		if !image && v.Origin == "original" {
			v.Origin = "source_only"
		}
	}
	if in.Capture != "" {
		v.markShown(v.Session, v.At)
	}
	for _, old := range f.Versions {
		row := w.figureRow(a, f, old)
		if sameFigureFiles(files, row.Files) || v.Origin == "missing" && old.Origin == "missing" && old.Session == v.Session && old.Turn == v.Turn && old.Description == v.Description {
			w.checkFigures(a, true)
			if v.Keep && !old.Keep || v.Requested && !old.Requested {
				old.Keep = true
				f.Revision++
			}
			if in.Capture != "" {
				old.markShown(v.Session, v.At)
			}
			if v.Requested {
				old.Requested = true
			}
			return w.commitFigure(a, f, old, true, in.Capture)
		}
	}
	if f.Revision != in.Revision {
		return nil, errors.New("图册已更新，请核对 revision 再追加版本")
	}
	w.checkFigures(a, true)
	if in.Aliases != nil {
		f.Aliases = in.Aliases
	}
	if in.Tags != nil {
		f.Tags = in.Tags
	}
	f.Revision++
	f.Versions = append(f.Versions, v)
	if in.Link {
		v.Links = files
	}
	if in.Asset != "" || in.Link || v.Origin == "missing" {
		return w.commitFigure(a, f, v, false, in.Capture)
	}
	for _, prior := range a.Items {
		if prior.Kind == "figures" && prior.Removed == "" && prior.Task == f.Task && sameFigureFiles(files, prior.Files) && w.verifyAsset(prior) == nil {
			v.Asset = prior.ID
			return w.commitFigure(a, f, v, true, in.Capture)
		}
	}
	x := artifact{ID: f.fileID(v.Number), Kind: "figures", Task: f.Task, Scene: f.Title, Sequence: v.Number, Source: in.Source, Keep: v.Keep, Dir: f.dir(v.Number), At: v.At}
	if _, found := a.find(x.ID); found == nil {
		return nil, errors.New("图册成果 ID 已占用")
	}
	for _, file := range files {
		file.Path = x.Dir + "/" + filepath.Base(file.Path)
		x.Files = append(x.Files, file)
	}
	v.Asset = x.ID
	if e = a.validateFigures(); e != nil {
		return nil, e
	}
	p, e := w.path(x.Dir)
	if e != nil {
		return nil, e
	}
	if exists(p) {
		if e = w.resumeFigure(x, sources); e != nil {
			return nil, e
		}
		a.Items = append(a.Items, x)
		result, err := w.commitFigure(a, f, v, false, in.Capture)
		if err == nil {
			w.finishFigureCopy(x)
		}
		return result, err
	}
	if e = w.publishAsset(a, x, sources); e != nil {
		return nil, e
	}
	w.finishFigureCopy(x)
	a.Items = append(a.Items, x)
	return w.figureReceipt(a, f, v, false, in.Capture), nil
}

func (w *workspace) commitFigure(a assets, f *figure, v *edition, dup bool, capture string) (any, error) {
	if e := a.validateFigures(); e != nil {
		return nil, e
	}
	if e := w.save(artifactFile, a); e != nil {
		return nil, e
	}
	return w.figureReceipt(a, f, v, dup, capture), nil
}
func (w *workspace) figureReceipt(a assets, f *figure, v *edition, dup bool, capture string) Object {
	out := Object{"id": f.ID, "version": v.Number, "revision": f.Revision, "entry": w.figureRow(a, f, v), "duplicate": dup}
	if capture != "" {
		if err := w.finishCapture(capture, "saved", f.ref(v.Number)); err != nil {
			out["inbox_warning"] = err.Error()
		}
	}
	w.galleryReceipt(a, out)
	if page, ok := out["gallery"].(string); ok {
		out["version_link"] = page + "#" + f.ref(v.Number)
	}
	return out
}
