package dm

import (
	"errors"
	"os"
	"path/filepath"
)

// A trusted project adapter may be able to enumerate the complete live
// working set (including hits) better than a filesystem watcher. Each
// lane reuses one file. A previous report is never valid for a fresh run.
type buildManifest struct {
	Nonce    string   `json:"nonce"`
	Complete bool     `json:"complete"`
	Children []string `json:"children"`
}

func (a *buildAttempt) prepareReport(w *workspace, env map[string]string) error {
	book, e := w.cacheBook()
	c := book[a.recipe.ReportGroup]
	if e != nil || c.Kind != "group" || c.Task != a.task {
		return errors.New("编译清单只能引用已登记的本任务缓存组")
	}
	a.report = "local/build-reports/" + a.task + "/" + a.lane + ".json"
	p, e := w.db(a.report)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	a.nonce = token()
	env["DEV_MGMT_BUILD_REPORT"], env["DEV_MGMT_BUILD_NONCE"] = p, a.nonce
	return nil
}

func (a *buildAttempt) acceptReport(w *workspace) bool {
	var report buildManifest
	p, e := w.db(a.report)
	if e != nil {
		return false
	}
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return false
	}
	data, e := os.ReadFile(p)
	if e != nil || decode(data, &report) != nil || a.nonce == "" || report.Nonce != a.nonce || len(report.Children) == 0 {
		return false
	}
	book, e := w.cacheBook()
	root := book[a.recipe.ReportGroup]
	if e != nil || root.Kind != "group" || root.Task != a.task {
		return false
	}
	ids := map[string]bool{}
	for _, name := range report.Children {
		c := cacheChild(root, name)
		if !portable(name) || !cacheLocation(c.Path) || ids[c.ID] {
			return false
		}
		dir, e := w.path(c.Path)
		if e != nil || unitIdentity(dir, c) == "" {
			return false
		}
		ids[c.ID] = true
	}
	a.recipe.Units = append(a.recipe.Units, keys(ids)...)
	a.recipe.Complete = a.recipe.Complete && report.Complete
	return true
}
