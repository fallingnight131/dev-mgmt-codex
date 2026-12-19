package dm

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const artifactFile = "artifacts/index.yaml"
const baselineFile = "artifacts/baselines.yaml"

type storedFile struct {
	Path string `json:"path"`
	SHA  string `json:"sha256" yaml:"sha256"`
	Size int64  `json:"bytes" yaml:"bytes"`
}
type artifact struct {
	ID       string       `json:"id"`
	Kind     string       `json:"kind"`
	Task     string       `json:"task"`
	Scene    string       `json:"scene"`
	Sequence int          `json:"sequence"`
	At       string       `json:"at"`
	Dir      string       `json:"directory" yaml:"directory"`
	Batch    string       `json:"batch,omitempty"`
	Case     string       `json:"case,omitempty"`
	Source   string       `json:"source"`
	Related  []string     `json:"related,omitempty"`
	Files    []storedFile `json:"files"`
	Keep     bool         `json:"keep"`
	Removed  string       `json:"removed,omitempty"`
}
type assets struct {
	Figures map[string]*figure `json:"figures,omitempty" yaml:"figures,omitempty"`
	Items   []artifact         `json:"items"`
}

func (w *workspace) assets() (assets, error) {
	var a assets
	e := optional(w.read(artifactFile, &a))
	return a, e
}
func (a assets) find(id string) (artifact, error) {
	for _, x := range a.Items {
		if x.ID == id {
			return x, nil
		}
	}
	return artifact{}, errors.New("未登记该成果")
}
func (w *workspace) verifyAsset(x artifact) error {
	if x.Removed != "" || len(x.Files) == 0 || !strings.HasPrefix(x.Dir, "artifacts/") {
		return errors.New("成果不可用")
	}
	for _, f := range x.Files {
		if !strings.HasPrefix(f.Path, x.Dir+"/") || filepath.ToSlash(filepath.Dir(f.Path)) != x.Dir {
			return errors.New("无效的成果路径")
		}
		p, e := w.path(f.Path)
		if e != nil {
			return e
		}
		st, e := os.Stat(p)
		if e != nil || !st.Mode().IsRegular() || st.Size() != f.Size {
			return fmt.Errorf("文件缺失或被修改 %s", f.Path)
		}
		sha, e := sumFile(p)
		if e != nil || sha != f.SHA {
			return fmt.Errorf("文件校验失败 %s", f.Path)
		}
	}
	return nil
}
func (w *workspace) asset(id string) (artifact, error) {
	index, e := w.assets()
	if e != nil {
		return artifact{}, e
	}
	x, e := index.find(id)
	if e != nil {
		return x, e
	}
	return x, w.verifyAsset(x)
}
func (w *workspace) checkEvidence(id, taskID, batchID string) error {
	x, e := w.asset(id)
	if e != nil {
		return e
	}
	if x.Batch != batchID || x.Task != taskID {
		return errors.New("成果与任务或批次不匹配")
	}
	return nil
}
func copyNew(src, dst string) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return errors.New("需要普通文件")
	}
	if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return e
	}
	out, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = io.Copy(out, f)
	if e == nil {
		e = out.Sync()
	}
	if err := out.Close(); e == nil {
		e = err
	}
	if e != nil {
		_ = os.Remove(dst)
	}
	return e
}
func folderName(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return r < 32 || strings.ContainsRune("/\\:*?\"<>|", r) })
	s := strings.Trim(strings.Join(parts, "-"), " .")
	r := []rune(s)
	if len(r) > 36 {
		s = string(r[:36])
	}
	if !portable(s) {
		return "输出"
	}
	return s
}

type saveAssetArgs struct {
	ID        string   `json:"id"`
	Task      string   `json:"task"`
	Scene     string   `json:"scene"`
	Kind      string   `json:"kind"`
	Batch     string   `json:"batch"`
	Case      string   `json:"case"`
	Source    string   `json:"source"`
	Files     []string `json:"files"`
	Keep      bool     `json:"keep"`
	Requested bool     `json:"user_requested"`
	Reviewed  bool     `json:"reviewed"`
}

func saveArtifact(w *workspace, in saveAssetArgs) (any, error) {
	return w.importAsset(in, nil)
}
func (w *workspace) importAsset(in saveAssetArgs, related []string) (artifact, error) {
	var x artifact
	if in.Kind == "" {
		in.Kind = "acceptance"
	}
	internal := len(related) > 0
	if !slices.Contains([]string{"acceptance", "builds", "reports", "screenshots"}, in.Kind) && !(internal && (in.Kind == "deliverables" || in.Kind == "comparison")) {
		return x, errors.New("未知成果类别")
	}
	if in.ID == "" {
		in.ID = "out-" + token()[:12]
	}
	if e := valid(in.ID); e != nil {
		return x, e
	}
	if !portable(in.Scene) || len(in.Files) == 0 || len(in.Files) > 100 || in.Source == "" || !in.Reviewed {
		return x, errors.New("需要场景、来源版本、经脱敏核对的文件及 reviewed=true")
	}
	if e := safeObject(in); e != nil {
		return x, e
	}
	title := ""
	if in.Task != "" {
		t, e := w.task(in.Task)
		if e != nil {
			return x, e
		}
		if e = w.taskRole(t, "primary", "operations", "research", "review", "troubleshooting"); e != nil {
			return x, e
		}
		title = folderName(t.Title)
	} else if in.Kind == "acceptance" || in.Batch != "" {
		return x, errors.New("请关联任务")
	} else if e := w.require("primary", "operations", "research", "review", "troubleshooting", "development"); e != nil {
		return x, e
	}
	if in.Batch != "" {
		a, e := w.acceptance()
		if e != nil {
			return x, e
		}
		if a.Active == nil || a.Active.ID != in.Batch {
			return x, errors.New("没有对应的活动批次")
		}
		if _, ok := a.Active.Tasks[in.Task]; !ok {
			return x, errors.New("该任务不在本批")
		}
	}
	index, e := w.assets()
	if e != nil {
		return x, e
	}
	seq := 1
	for _, item := range index.Items {
		if item.Kind == in.Kind && item.Task == in.Task && item.Scene == in.Scene {
			seq = max(seq, item.Sequence+1)
		}
	}
	x = artifact{ID: in.ID, Kind: in.Kind, Task: in.Task, Scene: in.Scene, At: now(), Sequence: seq, Batch: in.Batch, Case: in.Case, Source: in.Source, Related: related, Keep: in.Keep || in.Requested || in.Kind == "deliverables"}
	base := "artifacts/" + in.Kind + "/"
	if in.Kind == "comparison" {
		base = "artifacts/acceptance/"
	}
	if in.Task != "" {
		base += in.Task + "-" + title + "/"
	}
	base += in.Scene + "/"
	if in.Kind == "comparison" {
		base += "对比/"
	}
	x.Dir = base + time.Now().Format("20060102-150405")
	p, e := w.path(x.Dir)
	if e != nil {
		return x, e
	}
	if exists(p) {
		x.Dir += "-" + in.ID
	}
	sources := []string{}
	used := map[string]bool{}
	for _, src := range in.Files {
		p, e := w.path(src)
		if e != nil {
			return x, e
		}
		if protected(src) && !(internal && strings.HasPrefix(src, meta+"/cache/compare-")) {
			return x, errors.New("不能收录管理文件、密钥或本地配置")
		}
		if e = inspectContent(p); e != nil {
			return x, e
		}
		st, e := os.Stat(p)
		if e != nil {
			return x, e
		}
		h, e := sumFile(p)
		if e != nil {
			return x, e
		}
		name := filepath.Base(p)
		key := strings.ToLower(name)
		if used[key] {
			return x, errors.New("同一版本的文件名重复")
		}
		used[key] = true
		sources = append(sources, p)
		x.Files = append(x.Files, storedFile{x.Dir + "/" + name, h, st.Size()})
	}
	if prior, e := index.find(in.ID); e == nil {
		if prior.Task != x.Task || prior.Batch != x.Batch || prior.Scene != x.Scene || prior.Source != x.Source || prior.Kind != x.Kind || len(prior.Files) != len(x.Files) {
			return x, errors.New("成果 ID 已占用")
		}
		for i, f := range x.Files {
			if prior.Files[i].SHA != f.SHA || filepath.Base(prior.Files[i].Path) != filepath.Base(f.Path) {
				return x, errors.New("同 ID 成果的内容发生变化")
			}
		}
		return prior, w.verifyAsset(prior)
	}
	return x, w.publishAsset(index, x, sources)
}

// Claim an empty version directory. If a receipt cannot be written, remove
// only copies whose bytes still match the manifest. An interrupted process
// or an editor can leave files here, so a recursive delete is never safe.
func (w *workspace) publishAsset(index assets, x artifact, sources []string) (err error) {
	dir, e := w.path(x.Dir)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(dir), 0700); e != nil {
		return e
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		return e
	}
	written := 0
	defer func() {
		if err == nil {
			return
		}
		x.Files = x.Files[:written]
		if written > 0 {
			if e := w.verifyAsset(x); e != nil {
				err = errors.Join(err, fmt.Errorf("成果已变化，保留目录 %s: %w", x.Dir, e))
				return
			}
		}
		for _, f := range x.Files {
			err = errors.Join(err, os.Remove(filepath.Join(dir, filepath.Base(f.Path))))
		}
		err = errors.Join(err, os.Remove(dir))
		if x.Kind == "figures" && !exists(dir) {
			w.finishFigureCopy(x)
		}
	}()
	if x.Kind == "figures" {
		if e = w.startFigureCopy(x); e != nil {
			return e
		}
	}
	for i, f := range x.Files {
		dst, e := w.path(f.Path)
		if e != nil {
			return e
		}
		if e = copyNew(sources[i], dst); e != nil {
			return e
		}
		written++
	}
	if e = w.verifyAsset(x); e != nil {
		return e
	}
	index.Items = append(index.Items, x)
	linked := w.indexPictures(&index, x)
	if e = w.save(artifactFile, index); e != nil {
		return e
	}
	if linked {
		_ = w.publishGallery(index)
	}
	return nil
}

type listAssetsArgs struct {
	Task   string `json:"task"`
	Scene  string `json:"scene"`
	Kind   string `json:"kind"`
	Verify bool   `json:"verify"`
}

func listAssets(w *workspace, in listAssetsArgs) (any, error) {
	index, e := w.assets()
	if e != nil {
		return nil, e
	}
	items := []artifact{}
	issues := map[string]string{}
	for _, x := range index.Items {
		if in.Task != "" && x.Task != in.Task || in.Scene != "" && x.Scene != in.Scene || in.Kind != "" && x.Kind != in.Kind {
			continue
		}
		if in.Verify {
			if e := w.verifyAsset(x); e != nil {
				issues[x.ID] = e.Error()
			}
		}
		items = append(items, x)
	}
	return Object{"items": items, "issues": issues}, nil
}

type confirmAsset struct {
	ID      string `json:"id"`
	Confirm bool   `json:"confirm"`
}

func deliver(w *workspace, in confirmAsset) (any, error) {
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	x, e := w.asset(in.ID)
	if e != nil {
		return nil, e
	}
	var files []string
	for _, f := range x.Files {
		files = append(files, f.Path)
	}
	return w.importAsset(saveAssetArgs{Task: x.Task, Kind: "deliverables", Scene: x.Scene, Files: files, Source: x.ID, Reviewed: true}, []string{x.ID})
}
func keepAsset(w *workspace, in confirmAsset) (any, error) {
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	if e := w.require("primary", "operations", "development", "research"); e != nil {
		return nil, e
	}
	index, e := w.assets()
	if e != nil {
		return nil, e
	}
	for i, x := range index.Items {
		if x.ID == in.ID {
			if e = w.verifyAsset(x); e != nil {
				return nil, e
			}
			index.Items[i].Keep = true
			return index.Items[i], w.save(artifactFile, index)
		}
	}
	return nil, errors.New("未找到成果")
}

type baseline struct {
	ID         string `json:"id"`
	Asset      string `json:"artifact" yaml:"artifact"`
	Scope      string `json:"scope"`
	Conditions string `json:"conditions"`
	Replaces   string `json:"replaces,omitempty"`
}
type confirmedSample struct {
	Sample baseline     `json:"sample"`
	At     string       `json:"at"`
	By     string       `json:"by"`
	Files  []storedFile `json:"files"`
}
type baselineArgs struct {
	Sample  baseline `json:"sample"`
	Confirm bool     `json:"confirm"`
}

func (w *workspace) baselines() (map[string]confirmedSample, error) {
	var samples map[string]confirmedSample
	e := w.read(baselineFile, &samples)
	if errors.Is(e, os.ErrNotExist) {
		return map[string]confirmedSample{}, nil
	}
	if e != nil {
		return nil, e
	}
	if samples == nil {
		return nil, errors.New("基准索引无效，请先核对原始数据")
	}
	for id, v := range samples {
		if valid(id, v.Sample.Asset) != nil || v.Sample.ID != "" && v.Sample.ID != id {
			return nil, errors.New("基准索引与样本不匹配，请先核对原始数据")
		}
	}
	return samples, nil
}

func setBaseline(w *workspace, in baselineArgs) (any, error) {
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	if e := w.require("primary", "operations", "development"); e != nil {
		return nil, e
	}
	r := in.Sample
	if valid(r.ID) != nil || r.Scope == "" || r.Conditions == "" || safeObject(r) != nil {
		return nil, errors.New("请核对基准 ID、适用范围及比较条件")
	}
	x, e := w.asset(r.Asset)
	if e != nil {
		return nil, e
	}
	samples, e := w.baselines()
	if e != nil {
		return nil, e
	}
	if _, ok := samples[r.ID]; ok {
		return nil, errors.New("基准已有记录，请使用新 ID 和 replaces")
	}
	if _, ok := samples[r.Replaces]; r.Replaces != "" && !ok {
		return nil, errors.New("未找到被替换的样本")
	}
	samples[r.ID] = confirmedSample{r, now(), w.Actor, x.Files}
	return samples[r.ID], w.save(baselineFile, samples)
}

type pinnedSample struct {
	Sample  baseline     `json:"sample"`
	Files   []storedFile `json:"files"`
	Version int          `json:"version"`
	At      string       `json:"at"`
}

func (w *workspace) pinSamples(ids []string) (map[string]pinnedSample, error) {
	snap := map[string]pinnedSample{}
	if len(ids) == 0 {
		return snap, nil
	}
	samples, e := w.baselines()
	if e != nil {
		return nil, e
	}
	for _, id := range ids {
		r, ok := samples[id]
		if !ok {
			return nil, errors.New("无此基准")
		}
		x, e := w.asset(r.Sample.Asset)
		if e != nil || !slices.Equal(x.Files, r.Files) {
			return nil, errors.New("样本被修改或已丢失")
		}
		snap[id] = pinnedSample{r.Sample, r.Files, x.Sequence, r.At}
	}
	return snap, nil
}
