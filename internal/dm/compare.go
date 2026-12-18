package dm

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

type compareArgs struct {
	Left      string `json:"left"`
	Right     string `json:"right"`
	LeftFile  string `json:"left_file"`
	RightFile string `json:"right_file"`
}

func (w *workspace) loadImage(x artifact, name string) (image.Image, error) {
	path := ""
	for _, file := range x.Files {
		ext := strings.ToLower(filepath.Ext(file.Path))
		if ext != ".png" && ext != ".jpeg" && ext != ".jpg" {
			continue
		}
		if name != "" && filepath.Base(file.Path) != name {
			continue
		}
		if path != "" {
			return nil, errors.New("存在多个效果图，请指定文件名")
		}
		path = file.Path
	}
	if path == "" {
		if name != "" {
			return nil, errors.New("未找到指定效果图")
		}
		return nil, nil
	}
	p, e := w.path(path)
	if e != nil {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	cfg, _, e := image.DecodeConfig(f)
	if e != nil {
		return nil, e
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16000 || cfg.Height > 16000 || cfg.Width*cfg.Height > 24000000 {
		return nil, errors.New("请先按需要比较的页面或区域导出较小效果图")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return nil, e
	}
	img, _, e := image.Decode(f)
	return img, e
}
func compareAssets(w *workspace, in compareArgs) (any, error) {
	x, e := w.asset(in.Left)
	if e != nil {
		return nil, e
	}
	y, e := w.asset(in.Right)
	if e != nil {
		return nil, e
	}
	if x.ID == y.ID {
		return nil, errors.New("请选择不同版本")
	}
	result := Object{"left": x, "right": y, "same_source": x.Source == y.Source, "same_scene": x.Scene == y.Scene}
	a, e := w.loadImage(x, in.LeftFile)
	if e != nil {
		return result, e
	}
	b, e := w.loadImage(y, in.RightFile)
	if e != nil {
		return result, e
	}
	if a == nil || b == nil || y.Task == "" {
		result["rendered"] = false
		return result, nil
	}
	ab, bb := a.Bounds(), b.Bounds()
	width, height := ab.Dx()+bb.Dx()+12, max(ab.Dy(), bb.Dy())
	if width*height > 54000000 {
		return result, errors.New("对比图过大")
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{240, 241, 244, 255}), image.Point{}, draw.Src)
	draw.Draw(dst, image.Rect(0, 0, ab.Dx(), ab.Dy()), a, ab.Min, draw.Over)
	draw.Draw(dst, image.Rect(ab.Dx()+12, 0, width, bb.Dy()), b, bb.Min, draw.Over)
	tmp, e := w.db("cache", "compare-"+token()+".png")
	if e != nil {
		return nil, e
	}
	out, e := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	defer os.Remove(tmp)
	e = png.Encode(out, dst)
	err := out.Close()
	if e != nil || err != nil {
		return result, errors.Join(e, err)
	}
	comparison, e := w.importAsset(saveAssetArgs{Task: y.Task, Kind: "comparison", Scene: y.Scene, Source: x.ID + " / " + y.ID, Files: []string{w.rel(tmp)}, Reviewed: true}, []string{x.ID, y.ID})
	if e != nil {
		return result, e
	}
	result["rendered"] = true
	result["comparison"] = comparison
	return result, nil
}
