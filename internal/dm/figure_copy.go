package dm

import (
	"errors"
	"os"
	"path/filepath"
)

// A process may exit after claiming a directory but before publishing the
// manifest. Even identical files in an unclaimed folder belong to the user.
func (w *workspace) figureClaim(x artifact) (string, string, error) {
	path, e := w.db("state/figure-copies/" + fingerprint(x.Dir) + ".pending")
	return path, fingerprint([]any{x.ID, x.Dir, x.Task, x.Files}), e
}
func (w *workspace) startFigureCopy(x artifact) error {
	p, key, e := w.figureClaim(x)
	if e != nil {
		return e
	}
	if e = seed(p, []byte(key)); e != nil {
		return e
	}
	if b, e := os.ReadFile(p); e != nil || string(b) != key {
		return errors.New("上次图片复制记录不同，请先核实")
	}
	return nil
}
func (w *workspace) finishFigureCopy(x artifact) {
	p, key, e := w.figureClaim(x)
	if e == nil {
		if b, e := os.ReadFile(p); e == nil && string(b) == key {
			_ = os.Remove(p)
		}
	}
}
func (w *workspace) resumeFigure(x artifact, sources []string) error {
	p, key, e := w.figureClaim(x)
	if e != nil {
		return e
	}
	if b, e := os.ReadFile(p); e != nil || string(b) != key {
		return errors.New("版本目录已占用或复制记录不符，请核对原件")
	}
	dir, e := w.path(x.Dir)
	if e != nil {
		return e
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	allowed := map[string]string{}
	for _, f := range x.Files {
		allowed[filepath.Base(f.Path)] = f.SHA
	}
	for _, d := range entries {
		target, e := w.path(x.Dir, d.Name())
		if e != nil || !d.Type().IsRegular() || allowed[d.Name()] == "" {
			return errors.New("中断目录含未登记文件")
		}
		if h, e := sumFile(target); e != nil || h != allowed[d.Name()] {
			return errors.New("中断目录的原件已发生变化")
		}
	}
	for i, f := range x.Files {
		dst, e := w.path(f.Path)
		if e != nil {
			return e
		}
		if !exists(dst) {
			if e = copyNew(sources[i], dst); e != nil {
				return e
			}
		}
	}
	return w.verifyAsset(x)
}
